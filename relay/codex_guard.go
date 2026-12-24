package relay

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/MoeForge/moego/ojson"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// allowedCodexUserAgentPrefixes lists the lowercase User-Agent prefixes for
// official Codex clients and Codex app-server SDK wrappers permitted to access
// channels with codex_client_only enabled.
var allowedCodexUserAgentPrefixes = []string{
	"codex desktop/",
	"codex-tui/",
	"codex_vscode/",
	"codex_exec/",
	"codex_cli_rs/",
	"codex-cli/",
	"multica-agent-sdk/",
	"t3 code/",
}

// allowedCodexUserAgentPatterns matches Codex app-server wrapper User-Agents
// whose product prefix overlaps with non-Codex clients (e.g.
// "antigravity/hub/2.39.0" stays blocked while Codex app-server sends
// "Antigravity/0.179.0-alpha.5.1 (Mac OS 27.0.1; arm64) dumb (Antigravity; 1.0.6)").
var allowedCodexUserAgentPatterns = []*regexp.Regexp{
	regexp.MustCompile(`^antigravity/\d+\.\d+\.\d+[^\s]* \([^;()]+;[^()]+\)(?:\s+.*)?$`),
}

// IsAllowedCodexUserAgent reports whether rawUA matches an approved Codex client
// User-Agent prefix or Codex app-server pattern.
func IsAllowedCodexUserAgent(rawUA string) bool {
	lower := strings.ToLower(strings.TrimSpace(rawUA))
	if lower == "" {
		return false
	}
	for _, prefix := range allowedCodexUserAgentPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	for _, pattern := range allowedCodexUserAgentPatterns {
		if pattern.MatchString(lower) {
			return true
		}
	}
	return false
}

func extractClientUserAgent(c *gin.Context, info *relaycommon.RelayInfo) string {
	if c != nil && c.Request != nil {
		if ua := strings.TrimSpace(c.Request.Header.Get("User-Agent")); ua != "" {
			return ua
		}
	}
	if info != nil && len(info.RequestHeaders) > 0 {
		for k, v := range info.RequestHeaders {
			if strings.EqualFold(strings.TrimSpace(k), "user-agent") {
				if ua := strings.TrimSpace(v); ua != "" {
					return ua
				}
			}
		}
	}
	return ""
}

// ValidateCodexClientAccess enforces the channel's codex_client_only setting.
// Admin channel tests (info.IsChannelTest) are always exempted. Non-Codex
// requests fail fast with HTTP 403 and SkipRetry so they never reach CPR/OpenAI
// or degrade channel health.
func ValidateCodexClientAccess(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if info == nil || info.IsChannelTest || !info.ChannelSetting.CodexClientOnly {
		return nil
	}
	ua := extractClientUserAgent(c, info)
	if IsAllowedCodexUserAgent(ua) {
		return nil
	}
	return types.NewErrorWithStatusCode(
		errors.New("this OpenAI channel only allows Codex clients; please use Codex or switch to Claude/DeepSeek models"),
		types.ErrorCodeInvalidRequest,
		http.StatusForbidden,
		types.ErrOptionWithSkipRetry(),
	)
}

// validResponsesReasoningEfforts lists reasoning.effort values accepted on
// /v1/responses turns. Codex CLI maps local "persistent" mode to wire value
// "disabled" on /v1/responses because persistent reasoning uses a deadline
// instead of a fixed effort tier.
var validResponsesReasoningEfforts = map[string]struct{}{
	"none":       {},
	"minimal":    {},
	"low":        {},
	"medium":     {},
	"high":       {},
	"xhigh":      {},
	"max":        {},
	"ultra":      {},
	"persistent": {},
	"disabled":   {},
}

// invalidResponsesInputItemTypes lists known malformed or foreign-protocol
// input item types (for example legacy "local_shell" instead of
// "local_shell_call", or Anthropic Messages content block types) that OpenAI's
// Responses API always rejects with HTTP 400. A targeted denylist is used
// instead of a closed allowlist so forward-compatible Codex item types such as
// "additional_tools" are never erroneously rejected.
var invalidResponsesInputItemTypes = map[string]struct{}{
	"local_shell":            {},
	"tool_use":               {},
	"tool_result":            {},
	"thinking":               {},
	"redacted_thinking":      {},
	"server_tool_use":        {},
	"web_search_tool_result": {},
	"text":                   {},
	"image":                  {},
	"document":               {},
}

func isInvalidResponsesInputItemType(itemType string) bool {
	_, bad := invalidResponsesInputItemTypes[itemType]
	return bad
}

func preflightBadRequest(msg string) *types.NewAPIError {
	return types.NewErrorWithStatusCode(
		errors.New(msg),
		types.ErrorCodeInvalidRequest,
		http.StatusBadRequest,
		types.ErrOptionWithSkipRetry(),
	)
}

// ValidateResponsesPreflight performs lightweight structural validation on
// /v1/responses turn payloads before forwarding to upstream OpenAI OAuth pools
// so malformed requests are rejected locally with HTTP 400 + SkipRetry.
func ValidateResponsesPreflight(info *relaycommon.RelayInfo, rawBody []byte) *types.NewAPIError {
	if info == nil || info.IsChannelTest || !info.ChannelSetting.ResponsesPreflightValidation {
		return nil
	}
	if info.RelayMode != relayconstant.RelayModeResponses || info.GetFinalRequestRelayFormat() != types.RelayFormatOpenAIResponses {
		return nil
	}
	if len(rawBody) == 0 {
		return preflightBadRequest("empty request body for /v1/responses")
	}

	modelVal := ojson.GetBytes(rawBody, "model")
	if modelVal.Exists() && (modelVal.Type != ojson.String || strings.TrimSpace(modelVal.String()) == "") {
		return preflightBadRequest("invalid 'model': expected a non-empty string")
	}

	effortVal := ojson.GetBytes(rawBody, "reasoning.effort")
	if effortVal.Exists() && effortVal.Type != ojson.Null {
		if effortVal.Type != ojson.String {
			return preflightBadRequest("invalid 'reasoning.effort': expected a string")
		}
		effort := strings.ToLower(strings.TrimSpace(effortVal.String()))
		if effort != "" {
			if _, ok := validResponsesReasoningEfforts[effort]; !ok {
				return preflightBadRequest(fmt.Sprintf("invalid 'reasoning.effort': unsupported value %q", effortVal.String()))
			}
		}
	}

	inputVal := ojson.GetBytes(rawBody, "input")
	if !inputVal.Exists() || !inputVal.IsArray() {
		return nil
	}

	var validationErr *types.NewAPIError
	idx := 0
	inputVal.ForEach(func(_, item ojson.Result) bool {
		if !item.IsObject() {
			idx++
			return true
		}
		typeVal := item.Get("type")
		itemType := ""
		if typeVal.Exists() && typeVal.Type == ojson.String {
			itemType = strings.TrimSpace(typeVal.String())
			if itemType != "" && isInvalidResponsesInputItemType(itemType) {
				validationErr = preflightBadRequest(fmt.Sprintf("invalid 'input[%d].type': unsupported item type %q", idx, itemType))
				return false
			}
		}

		idVal := item.Get("id")
		itemID := ""
		if idVal.Exists() && idVal.Type == ojson.String {
			itemID = strings.TrimSpace(idVal.String())
		}

		switch {
		case itemType == "reasoning":
			if itemID != "" && !strings.HasPrefix(itemID, "rs") {
				validationErr = preflightBadRequest(fmt.Sprintf("invalid 'input[%d].id': %q; expected an ID that begins with 'rs'", idx, itemID))
				return false
			}
			contentVal := item.Get("content")
			if contentVal.Exists() && contentVal.IsArray() && len(contentVal.Array()) > 0 {
				validationErr = preflightBadRequest(fmt.Sprintf("invalid 'input[%d].content': reasoning item must not contain non-empty content array", idx))
				return false
			}
		case itemType == "mcp_call" || strings.HasPrefix(itemType, "mcp_"):
			if itemID != "" && !strings.HasPrefix(itemID, "mcp") {
				validationErr = preflightBadRequest(fmt.Sprintf("invalid 'input[%d].id': %q; expected an ID that begins with 'mcp'", idx, itemID))
				return false
			}
		}

		idx++
		return true
	})

	return validationErr
}
