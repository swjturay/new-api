package deepseek

import (
	"maps"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/tidwall/gjson"
)

// deepSeekThinkingPlaceholder is a single-space protocol placeholder for
// missing historical thinking turns when DeepSeek's thinking mode is active.
// It matches responses_reasoning.go and never fabricates model reasoning text.
const deepSeekThinkingPlaceholder = " "

func isOfficialDeepSeekBaseURL(info *relaycommon.RelayInfo) bool {
	baseURL := "https://api.deepseek.com"
	if info != nil && info.ChannelMeta != nil && strings.TrimSpace(info.ChannelBaseUrl) != "" {
		baseURL = strings.TrimSpace(info.ChannelBaseUrl)
	}
	upstream, err := url.Parse(baseURL)
	return err == nil &&
		strings.EqualFold(upstream.Scheme, "https") &&
		strings.EqualFold(upstream.Hostname(), "api.deepseek.com") &&
		(upstream.Port() == "" || upstream.Port() == "443")
}

func deepSeekEffectiveModel(info *relaycommon.RelayInfo, requestModel string) string {
	if info != nil && info.ChannelMeta != nil && strings.TrimSpace(info.UpstreamModelName) != "" {
		return strings.TrimSpace(info.UpstreamModelName)
	}
	return strings.TrimSpace(requestModel)
}

func isDefaultThinkingDeepSeekModel(model string) bool {
	normalized := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(normalized, "deepseek-reasoner") ||
		strings.HasPrefix(normalized, "deepseek-flash") ||
		strings.HasPrefix(normalized, "deepseek-v4")
}

func deepSeekThinkingMayBeActive(modelName string, thinkingType string) bool {
	switch strings.ToLower(strings.TrimSpace(thinkingType)) {
	case "disabled":
		return false
	case "enabled", "adaptive":
		return true
	default:
		return isDefaultThinkingDeepSeekModel(modelName)
	}
}

func openAIThinkingType(raw common.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	return strings.TrimSpace(gjson.GetBytes(raw, "type").String())
}

func claudeThinkingType(thinking *dto.Thinking) string {
	if thinking == nil {
		return ""
	}
	return strings.TrimSpace(thinking.Type)
}

// ensureDeepSeekChatReasoningPlaceholders fills a single-space placeholder on
// historical assistant messages that lack reasoning_content while DeepSeek
// thinking mode may be active, preventing 400
// "The `reasoning_content` in the thinking mode must be passed back to the API."
func ensureDeepSeekChatReasoningPlaceholders(info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) {
	if request == nil || len(request.Messages) == 0 || !isOfficialDeepSeekBaseURL(info) {
		return
	}
	model := deepSeekEffectiveModel(info, request.Model)
	if !deepSeekThinkingMayBeActive(model, openAIThinkingType(request.THINKING)) {
		return
	}

	var cloned []dto.Message
	for i := range request.Messages {
		if strings.TrimSpace(request.Messages[i].Role) != "assistant" {
			continue
		}
		if request.Messages[i].ReasoningContent != nil && *request.Messages[i].ReasoningContent != "" {
			continue
		}
		if cloned == nil {
			cloned = append([]dto.Message(nil), request.Messages...)
		}
		placeholder := deepSeekThinkingPlaceholder
		cloned[i].ReasoningContent = &placeholder
	}
	if cloned != nil {
		request.Messages = cloned
	}
}

// ensureDeepSeekClaudeThinkingPlaceholders ensures every historical assistant
// message carries a non-empty thinking block when DeepSeek's Anthropic endpoint
// runs in thinking mode, preventing 400
// "The `content[].thinking` in the thinking mode must be passed back to the API."
func ensureDeepSeekClaudeThinkingPlaceholders(info *relaycommon.RelayInfo, request *dto.ClaudeRequest) {
	if request == nil || len(request.Messages) == 0 || !isOfficialDeepSeekBaseURL(info) {
		return
	}
	model := deepSeekEffectiveModel(info, request.Model)
	if !deepSeekThinkingMayBeActive(model, claudeThinkingType(request.Thinking)) {
		return
	}

	var cloned []dto.ClaudeMessage
	for i := range request.Messages {
		if strings.TrimSpace(request.Messages[i].Role) != "assistant" {
			continue
		}
		updated, changed := ensureClaudeAssistantThinkingContent(request.Messages[i].Content)
		if !changed {
			continue
		}
		if cloned == nil {
			cloned = append([]dto.ClaudeMessage(nil), request.Messages...)
		}
		cloned[i].Content = updated
	}
	if cloned != nil {
		request.Messages = cloned
	}
}

func ensureClaudeAssistantThinkingContent(content any) (any, bool) {
	switch c := content.(type) {
	case nil:
		return []any{newClaudeThinkingBlockMap()}, true
	case string:
		blocks := make([]any, 0, 2)
		blocks = append(blocks, newClaudeThinkingBlockMap())
		if c != "" {
			blocks = append(blocks, map[string]any{
				"type": "text",
				"text": c,
			})
		}
		return blocks, true
	case []any:
		return ensureClaudeThinkingInAnySlice(c)
	case []dto.ClaudeMediaMessage:
		return ensureClaudeThinkingInMediaSlice(c)
	default:
		return content, false
	}
}

func newClaudeThinkingBlockMap() map[string]any {
	return map[string]any{
		"type":     "thinking",
		"thinking": deepSeekThinkingPlaceholder,
	}
}

func ensureClaudeThinkingInAnySlice(blocks []any) ([]any, bool) {
	emptyThinkingIdx := -1
	for i, raw := range blocks {
		switch b := raw.(type) {
		case map[string]any:
			kind, _ := b["type"].(string)
			switch kind {
			case "redacted_thinking":
				return blocks, false
			case "thinking":
				if text, ok := b["thinking"].(string); ok && text != "" {
					return blocks, false
				}
				if emptyThinkingIdx < 0 {
					emptyThinkingIdx = i
				}
			}
		case dto.ClaudeMediaMessage:
			switch b.Type {
			case "redacted_thinking":
				return blocks, false
			case "thinking":
				if b.ThinkingText() != nil {
					return blocks, false
				}
				if emptyThinkingIdx < 0 {
					emptyThinkingIdx = i
				}
			}
		}
	}

	if emptyThinkingIdx >= 0 {
		out := append([]any(nil), blocks...)
		switch b := out[emptyThinkingIdx].(type) {
		case map[string]any:
			copied := maps.Clone(b)
			copied["thinking"] = deepSeekThinkingPlaceholder
			out[emptyThinkingIdx] = copied
		case dto.ClaudeMediaMessage:
			placeholder := deepSeekThinkingPlaceholder
			b.Thinking = &placeholder
			out[emptyThinkingIdx] = b
		}
		return out, true
	}

	out := make([]any, 0, len(blocks)+1)
	out = append(out, newClaudeThinkingBlockMap())
	out = append(out, blocks...)
	return out, true
}

func ensureClaudeThinkingInMediaSlice(blocks []dto.ClaudeMediaMessage) ([]dto.ClaudeMediaMessage, bool) {
	emptyThinkingIdx := -1
	for i := range blocks {
		switch blocks[i].Type {
		case "redacted_thinking":
			return blocks, false
		case "thinking":
			if blocks[i].ThinkingText() != nil {
				return blocks, false
			}
			if emptyThinkingIdx < 0 {
				emptyThinkingIdx = i
			}
		}
	}

	if emptyThinkingIdx >= 0 {
		out := append([]dto.ClaudeMediaMessage(nil), blocks...)
		placeholder := deepSeekThinkingPlaceholder
		out[emptyThinkingIdx].Thinking = &placeholder
		return out, true
	}

	placeholder := deepSeekThinkingPlaceholder
	out := make([]dto.ClaudeMediaMessage, 0, len(blocks)+1)
	out = append(out, dto.ClaudeMediaMessage{
		Type:     "thinking",
		Thinking: &placeholder,
	})
	out = append(out, blocks...)
	return out, true
}
