package advancedcustom

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const (
	maxExplicitSessionHeaderLength = 255
	anthropicBillingHeaderPrefix   = "x-anthropic-billing-header:"
)

// explicitSessionHeaderNames lists client session headers in priority order.
// Mirrors the explicit header precedence used by Claude Code, OpenCode, and Codex.
var explicitSessionHeaderNames = []string{
	"X-Claude-Code-Session-Id",
	"X-Session-Affinity",
	"X-Session-Id",
	"session_id",
	"session-id",
	"conversation_id",
	"conversation-id",
	"thread-id",
	"X-Conversation-Id",
	"X-OpenCode-Session",
}

// attachCrossProtocolResponsesSessionAffinity ensures converted OpenAI Responses
// requests carry a stable, tenant-isolated prompt_cache_key (body) and session_id
// (header) so downstream pools (e.g. CPR strict affinity) preserve sticky routing
// and prompt cache hits across turns.
func (a *Adaptor) attachCrossProtocolResponsesSessionAffinity(
	c *gin.Context,
	info *relaycommon.RelayInfo,
	sourceRequest any,
	responsesRequest *dto.OpenAIResponsesRequest,
) {
	if responsesRequest == nil || (info != nil && info.IsChannelTest) {
		return
	}

	rawSessionID := extractJSONStringValue(responsesRequest.PromptCacheKey)
	if rawSessionID == "" {
		rawSessionID = deriveCrossProtocolResponsesSessionID(c, info, sourceRequest)
	}
	if rawSessionID == "" {
		return
	}

	effectiveSessionID := rawSessionID
	if strings.TrimSpace(responsesRequest.PreviousResponseID) == "" &&
		common.GetContextKeyString(c, appconstant.ContextKeyPreviousResponseID) == "" &&
		common.GetContextKeyInt(c, appconstant.ContextKeyResponsesBoundChannel) == 0 {
		effectiveSessionID, _ = service.ResolveSaltedOpenAISessionID(c, tenantSessionScope(info), rawSessionID)
	}

	raw, err := json.Marshal(effectiveSessionID)
	if err != nil {
		return
	}
	responsesRequest.PromptCacheKey = raw
	a.derivedResponsesSessionID = effectiveSessionID
}

// applyResponsesSessionHeader propagates the derived cross-protocol session ID as
// the upstream session_id header when no explicit session_id header is present.
func (a *Adaptor) applyResponsesSessionHeader(header *http.Header) {
	if header == nil || a.derivedResponsesSessionID == "" {
		return
	}
	if strings.TrimSpace(header.Get("session_id")) == "" {
		header.Set("session_id", a.derivedResponsesSessionID)
	}
}

func deriveCrossProtocolResponsesSessionID(c *gin.Context, info *relaycommon.RelayInfo, sourceRequest any) string {
	tenant := tenantSessionScope(info)

	// Tier 1: Explicit session header from client (Claude Code, OpenCode, etc.).
	if hdrVal := extractExplicitSessionHeader(c, info); hdrVal != "" {
		return deterministicSessionUUID("hdr|" + tenant + "|" + hdrVal)
	}

	// Tier 2: Explicit session identity inside request metadata (e.g. Claude metadata.user_id).
	if metaSeed := extractRequestMetadataSessionSeed(sourceRequest); metaSeed != "" {
		return deterministicSessionUUID("meta|" + tenant + "|" + metaSeed)
	}

	// Tier 3: Stateless prefix fingerprint (tenant + model + stable system + first user message).
	// Across turns of the same multi-turn conversation, system (minus volatile billing headers)
	// and the first user message stay constant, yielding the same session UUID without server state.
	if prefixSeed := buildStatelessPrefixSeed(info, sourceRequest); prefixSeed != "" {
		return deterministicSessionUUID("prefix|" + tenant + "|" + prefixSeed)
	}

	return ""
}

func tenantSessionScope(info *relaycommon.RelayInfo) string {
	if info == nil {
		return "anon"
	}
	if info.TokenId > 0 {
		return fmt.Sprintf("token:%d", info.TokenId)
	}
	if info.UserId > 0 {
		return fmt.Sprintf("user:%d", info.UserId)
	}
	return "anon"
}

func extractExplicitSessionHeader(c *gin.Context, info *relaycommon.RelayInfo) string {
	if c != nil && c.Request != nil {
		for _, name := range explicitSessionHeaderNames {
			if val := sanitizeSessionToken(c.Request.Header.Get(name)); val != "" {
				return val
			}
		}
	}
	if info != nil && len(info.RequestHeaders) > 0 {
		for _, name := range explicitSessionHeaderNames {
			for k, v := range info.RequestHeaders {
				if strings.EqualFold(strings.TrimSpace(k), name) {
					if val := sanitizeSessionToken(v); val != "" {
						return val
					}
				}
			}
		}
	}
	return ""
}

func sanitizeSessionToken(raw string) string {
	val := strings.TrimSpace(raw)
	if val == "" || len(val) > maxExplicitSessionHeaderLength {
		return ""
	}
	for i := 0; i < len(val); i++ {
		if val[i] < 0x20 || val[i] == 0x7f {
			return ""
		}
	}
	return val
}

func extractRequestMetadataSessionSeed(sourceRequest any) string {
	switch req := sourceRequest.(type) {
	case *dto.ClaudeRequest:
		if req == nil || len(req.Metadata) == 0 {
			return ""
		}
		var meta struct {
			UserID string `json:"user_id"`
		}
		if err := json.Unmarshal(req.Metadata, &meta); err != nil {
			return ""
		}
		return parseClaudeMetadataUserIDSession(meta.UserID)
	case *dto.GeneralOpenAIRequest:
		if req == nil || len(req.User) == 0 {
			return ""
		}
		if userStr := extractJSONStringValue(req.User); userStr != "" {
			return parseClaudeMetadataUserIDSession(userStr)
		}
	}
	return ""
}

// parseClaudeMetadataUserIDSession extracts a stable session seed from Claude Code's
// metadata.user_id, supporting both:
//   - legacy format: "user_<device>_account_<uuid>_session_<sessionID>" (or "..._session_<sessionID>")
//   - JSON format:   `{"device_id":"...","account_uuid":"...","session_id":"..."}`
func parseClaudeMetadataUserIDSession(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	if strings.HasPrefix(trimmed, "{") {
		var parsed struct {
			DeviceID    string `json:"device_id"`
			AccountUUID string `json:"account_uuid"`
			SessionID   string `json:"session_id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			sid := sanitizeSessionToken(parsed.SessionID)
			if sid != "" {
				return strings.Join([]string{
					"claude-json",
					strings.TrimSpace(parsed.DeviceID),
					strings.TrimSpace(parsed.AccountUUID),
					sid,
				}, "|")
			}
		}
	}

	const sessionMarker = "_session_"
	idx := strings.LastIndex(trimmed, sessionMarker)
	if idx < 0 {
		return ""
	}
	sid := sanitizeSessionToken(trimmed[idx+len(sessionMarker):])
	if sid == "" {
		return ""
	}
	prefix := strings.TrimSpace(trimmed[:idx])
	return "claude-uid|" + prefix + "|" + sid
}

func buildStatelessPrefixSeed(info *relaycommon.RelayInfo, sourceRequest any) string {
	model := ""
	if info != nil {
		model = strings.TrimSpace(info.OriginModelName)
		if model == "" {
			model = strings.TrimSpace(info.UpstreamModelName)
		}
	}

	switch req := sourceRequest.(type) {
	case *dto.ClaudeRequest:
		if req == nil {
			return ""
		}
		if model == "" {
			model = strings.TrimSpace(req.Model)
		}
		sysCanon := canonicalizeClaudeSystem(req.System)
		firstUser := firstClaudeUserMessageCanonical(req.Messages)
		if sysCanon == "" && firstUser == "" {
			return ""
		}
		return "claude|" + model + "|" + sha256Hex(sysCanon) + "|" + sha256Hex(firstUser)

	case *dto.GeneralOpenAIRequest:
		if req == nil {
			return ""
		}
		if model == "" {
			model = strings.TrimSpace(req.Model)
		}
		sysCanon, firstUser := extractOpenAIChatPrefix(req.Messages)
		if sysCanon == "" && firstUser == "" {
			return ""
		}
		return "oaichat|" + model + "|" + sha256Hex(sysCanon) + "|" + sha256Hex(firstUser)

	case *dto.GeminiChatRequest:
		if req == nil {
			return ""
		}
		sysCanon := ""
		if req.SystemInstructions != nil {
			sysCanon = canonicalJSONString(req.SystemInstructions)
		}
		firstUser := ""
		for _, content := range req.Contents {
			role := strings.ToLower(strings.TrimSpace(content.Role))
			if role == "" || role == "user" {
				canon := canonicalJSONString(content.Parts)
				if canon != "" && canon != "null" && canon != "[]" {
					firstUser = canon
					break
				}
			}
		}
		if sysCanon == "" && firstUser == "" {
			return ""
		}
		return "gemini|" + model + "|" + sha256Hex(sysCanon) + "|" + sha256Hex(firstUser)
	}
	return ""
}

// canonicalizeClaudeSystem normalizes the Claude system prompt while stripping
// volatile per-request headers (e.g. x-anthropic-billing-header with changing cch)
// and ephemeral cache_control markers so multi-turn hashes stay identical.
func canonicalizeClaudeSystem(sys any) string {
	if sys == nil {
		return ""
	}
	raw, err := json.Marshal(sys)
	if err != nil || len(raw) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == `""` || trimmed == "[]" {
		return ""
	}

	var strVal string
	if err := json.Unmarshal(raw, &strVal); err == nil {
		strVal = strings.TrimSpace(strVal)
		if strVal == "" || isAnthropicVolatileBillingText(strVal) {
			return ""
		}
		return strVal
	}

	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err == nil {
		filtered := make([]map[string]any, 0, len(blocks))
		for _, b := range blocks {
			if b == nil {
				continue
			}
			if text, ok := b["text"].(string); ok && isAnthropicVolatileBillingText(text) {
				continue
			}
			cp := make(map[string]any, len(b))
			for k, v := range b {
				if k == "cache_control" {
					continue
				}
				cp[k] = v
			}
			filtered = append(filtered, cp)
		}
		if len(filtered) == 0 {
			return ""
		}
		return canonicalJSONString(filtered)
	}

	return canonicalJSONString(sys)
}

func isAnthropicVolatileBillingText(text string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), anthropicBillingHeaderPrefix)
}

func firstClaudeUserMessageCanonical(msgs []dto.ClaudeMessage) string {
	for _, msg := range msgs {
		if !strings.EqualFold(strings.TrimSpace(msg.Role), "user") {
			continue
		}
		canon := canonicalizeMessageContent(msg.Content)
		if canon != "" {
			return canon
		}
	}
	return ""
}

func extractOpenAIChatPrefix(msgs []dto.Message) (string, string) {
	var sysParts []string
	firstUser := ""
	for _, msg := range msgs {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		switch role {
		case "system", "developer":
			if canon := canonicalizeMessageContent(msg.Content); canon != "" {
				sysParts = append(sysParts, role+":"+canon)
			}
		case "user":
			if firstUser == "" {
				if canon := canonicalizeMessageContent(msg.Content); canon != "" {
					firstUser = canon
				}
			}
		}
	}
	return strings.Join(sysParts, "\n"), firstUser
}

func canonicalizeMessageContent(content any) string {
	if content == nil {
		return ""
	}
	raw, err := json.Marshal(content)
	if err != nil || len(raw) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == `""` || trimmed == "[]" {
		return ""
	}
	var strVal string
	if err := json.Unmarshal(raw, &strVal); err == nil {
		return strings.TrimSpace(strVal)
	}
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err == nil {
		cleaned := make([]map[string]any, 0, len(blocks))
		for _, b := range blocks {
			if b == nil {
				continue
			}
			cp := make(map[string]any, len(b))
			for k, v := range b {
				if k == "cache_control" {
					continue
				}
				cp[k] = v
			}
			cleaned = append(cleaned, cp)
		}
		if len(cleaned) == 0 {
			return ""
		}
		return canonicalJSONString(cleaned)
	}
	return canonicalJSONString(content)
}

func canonicalJSONString(v any) string {
	if v == nil {
		return ""
	}
	// Round-trip through any so map keys are sorted deterministically by encoding/json.
	raw, err := json.Marshal(v)
	if err != nil || len(raw) == 0 {
		return ""
	}
	var normalized any
	if err := json.Unmarshal(raw, &normalized); err != nil {
		return strings.TrimSpace(string(raw))
	}
	out, err := json.Marshal(normalized)
	if err != nil {
		return strings.TrimSpace(string(raw))
	}
	s := strings.TrimSpace(string(out))
	if s == "null" {
		return ""
	}
	return s
}

func extractJSONStringValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func sha256Hex(s string) string {
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", sum[:16])
}

// deterministicSessionUUID formats a SHA-256 digest into a standard 36-byte
// RFC 4122 UUIDv5-shaped string matching native OpenAI Responses session IDs.
func deterministicSessionUUID(seed string) string {
	sum := sha256.Sum256([]byte("newapi:responses-session:v1:" + seed))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x50 // version 5
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
