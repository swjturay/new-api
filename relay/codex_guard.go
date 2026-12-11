package relay

import (
	"errors"
	"fmt"
	"net/http"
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

// IsAllowedCodexUserAgent reports whether rawUA matches an approved Codex client
// User-Agent prefix.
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

var validResponsesReasoningEfforts = map[string]struct{}{
	"none":    {},
	"minimal": {},
	"low":     {},
	"medium":  {},
	"high":    {},
	"xhigh":   {},
}

var validResponsesInputItemTypes = map[string]struct{}{
	"message":                 {},
	"item_reference":          {},
	"reasoning":               {},
	"function_call":           {},
	"function_call_output":    {},
	"computer_call":           {},
	"computer_call_output":    {},
	"web_search_call":         {},
	"file_search_call":        {},
	"image_generation_call":   {},
	"code_interpreter_call":   {},
	"local_shell_call":        {},
	"local_shell_call_output": {},
	"shell_call":              {},
	"shell_call_output":       {},
	"apply_patch_call":        {},
	"apply_patch_call_output": {},
	"custom_tool_call":        {},
	"custom_tool_call_output": {},
	"mcp_list_tools":          {},
	"mcp_approval_request":    {},
	"mcp_approval_response":   {},
	"mcp_call":                {},
	"compaction":              {},
	"compaction_summary":      {},
	"tool_search_call":        {},
	"tool_search_output":      {},
}

func isValidResponsesInputItemType(itemType string) bool {
	if _, ok := validResponsesInputItemTypes[itemType]; ok {
		return true
	}
	// Allow forward-compatible OpenAI Responses tool/compaction item types while
	// rejecting known invalid values such as "local_shell", "tool_use", "thinking".
	if strings.HasPrefix(itemType, "mcp_") ||
		strings.HasPrefix(itemType, "compaction") ||
		strings.HasSuffix(itemType, "_call") ||
		strings.HasSuffix(itemType, "_call_output") {
		return true
	}
	return false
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
			if itemType != "" && !isValidResponsesInputItemType(itemType) {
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
