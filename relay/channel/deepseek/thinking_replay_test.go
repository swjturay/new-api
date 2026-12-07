package deepseek

import (
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeepSeekChatReasoningPlaceholders(t *testing.T) {
	t.Run("fills missing and empty reasoning_content without overwriting existing", func(t *testing.T) {
		raw := `{
			"model": "deepseek-flash",
			"messages": [
				{"role": "user", "content": "call ping"},
				{"role": "assistant", "content": "", "tool_calls": [{"id": "c1", "type": "function", "function": {"name": "ping", "arguments": "{}"}}]},
				{"role": "tool", "tool_call_id": "c1", "content": "pong"},
				{"role": "assistant", "content": "kept", "reasoning_content": "real thought"},
				{"role": "assistant", "content": "empty", "reasoning_content": ""}
			]
		}`
		req := &dto.GeneralOpenAIRequest{}
		require.NoError(t, common.UnmarshalJsonStr(raw, req))
		info := &relaycommon.RelayInfo{
			OriginModelName: "deepseek-flash",
			RelayFormat:     types.RelayFormatOpenAI,
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "deepseek-flash"},
		}
		converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, req)
		require.NoError(t, err)
		wire, err := common.Marshal(converted)
		require.NoError(t, err)
		parsed := ojson.ParseBytes(wire)

		assert.False(t, parsed.Get("messages.0.reasoning_content").Exists())
		assert.Equal(t, " ", parsed.Get("messages.1.reasoning_content").String())
		assert.False(t, parsed.Get("messages.2.reasoning_content").Exists())
		assert.Equal(t, "real thought", parsed.Get("messages.3.reasoning_content").String())
		assert.Equal(t, " ", parsed.Get("messages.4.reasoning_content").String())
	})

	t.Run("skips when thinking is disabled via suffix or explicit field", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
			mdl  string
		}{
			{
				name: "none suffix",
				mdl:  "deepseek-flash-none",
				body: `{"model":"deepseek-flash-none","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"ok"}]}`,
			},
			{
				name: "explicit disabled",
				mdl:  "deepseek-flash",
				body: `{"model":"deepseek-flash","thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"ok"}]}`,
			},
			{
				name: "non-thinking deepseek-chat default",
				mdl:  "deepseek-chat",
				body: `{"model":"deepseek-chat","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"ok"}]}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := &dto.GeneralOpenAIRequest{}
				require.NoError(t, common.UnmarshalJsonStr(tc.body, req))
				info := &relaycommon.RelayInfo{
					OriginModelName: tc.mdl,
					RelayFormat:     types.RelayFormatOpenAI,
					ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: tc.mdl},
				}
				converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, req)
				require.NoError(t, err)
				wire, err := common.Marshal(converted)
				require.NoError(t, err)
				assert.False(t, ojson.GetBytes(wire, "messages.1.reasoning_content").Exists())
			})
		}
	})

	t.Run("fills deepseek-chat when thinking is explicitly enabled", func(t *testing.T) {
		req := &dto.GeneralOpenAIRequest{}
		require.NoError(t, common.UnmarshalJsonStr(
			`{"model":"deepseek-chat","thinking":{"type":"enabled"},"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"ok"}]}`,
			req,
		))
		info := &relaycommon.RelayInfo{
			OriginModelName: "deepseek-chat",
			RelayFormat:     types.RelayFormatOpenAI,
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "deepseek-chat"},
		}
		converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, req)
		require.NoError(t, err)
		wire, err := common.Marshal(converted)
		require.NoError(t, err)
		assert.Equal(t, " ", ojson.GetBytes(wire, "messages.1.reasoning_content").String())
	})

	t.Run("skips non-official custom base URL", func(t *testing.T) {
		req := &dto.GeneralOpenAIRequest{}
		require.NoError(t, common.UnmarshalJsonStr(
			`{"model":"deepseek-flash","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"ok"}]}`,
			req,
		))
		info := &relaycommon.RelayInfo{
			OriginModelName: "deepseek-flash",
			RelayFormat:     types.RelayFormatOpenAI,
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "deepseek-flash",
				ChannelBaseUrl:    "https://proxy.example.com",
			},
		}
		converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, info, req)
		require.NoError(t, err)
		wire, err := common.Marshal(converted)
		require.NoError(t, err)
		assert.False(t, ojson.GetBytes(wire, "messages.1.reasoning_content").Exists())
	})
}

func TestDeepSeekClaudeThinkingPlaceholders(t *testing.T) {
	t.Run("prepends thinking block for tool_use, string, and empty thinking without altering valid thinking or redacted_thinking", func(t *testing.T) {
		raw := `{
			"model": "deepseek-flash",
			"max_tokens": 64,
			"messages": [
				{"role": "user", "content": "call ping"},
				{"role": "assistant", "content": [{"type": "tool_use", "id": "toolu_1", "name": "ping", "input": {}}]},
				{"role": "user", "content": [{"type": "tool_result", "tool_use_id": "toolu_1", "content": "pong"}]},
				{"role": "assistant", "content": "plain string answer"},
				{"role": "user", "content": "more"},
				{"role": "assistant", "content": [{"type": "thinking", "thinking": "", "signature": "sig-1"}, {"type": "text", "text": "empty thinking"}]},
				{"role": "user", "content": "more2"},
				{"role": "assistant", "content": [{"type": "thinking", "thinking": "keep me", "signature": "sig-2"}, {"type": "text", "text": "valid"}]},
				{"role": "user", "content": "more3"},
				{"role": "assistant", "content": [{"type": "redacted_thinking", "data": "opaque"}, {"type": "text", "text": "redacted"}]}
			]
		}`
		req := &dto.ClaudeRequest{}
		require.NoError(t, common.UnmarshalJsonStr(raw, req))
		info := &relaycommon.RelayInfo{
			OriginModelName: "deepseek-flash",
			RelayFormat:     types.RelayFormatClaude,
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "deepseek-flash"},
		}
		converted, err := (&Adaptor{}).ConvertClaudeRequest(nil, info, req)
		require.NoError(t, err)
		wire, err := common.Marshal(converted)
		require.NoError(t, err)
		parsed := ojson.ParseBytes(wire)

		// Message 1: tool_use gets prepended thinking placeholder
		assert.Equal(t, "thinking", parsed.Get("messages.1.content.0.type").String())
		assert.Equal(t, " ", parsed.Get("messages.1.content.0.thinking").String())
		assert.Equal(t, "tool_use", parsed.Get("messages.1.content.1.type").String())
		assert.Equal(t, "toolu_1", parsed.Get("messages.1.content.1.id").String())

		// Message 3: plain string becomes [thinking, text]
		assert.Equal(t, "thinking", parsed.Get("messages.3.content.0.type").String())
		assert.Equal(t, " ", parsed.Get("messages.3.content.0.thinking").String())
		assert.Equal(t, "text", parsed.Get("messages.3.content.1.type").String())
		assert.Equal(t, "plain string answer", parsed.Get("messages.3.content.1.text").String())

		// Message 5: empty thinking filled in place, signature preserved
		assert.Equal(t, "thinking", parsed.Get("messages.5.content.0.type").String())
		assert.Equal(t, " ", parsed.Get("messages.5.content.0.thinking").String())
		assert.Equal(t, "sig-1", parsed.Get("messages.5.content.0.signature").String())
		assert.Equal(t, "text", parsed.Get("messages.5.content.1.type").String())

		// Message 7: existing non-empty thinking untouched
		assert.Equal(t, "keep me", parsed.Get("messages.7.content.0.thinking").String())
		assert.Equal(t, "sig-2", parsed.Get("messages.7.content.0.signature").String())

		// Message 9: redacted_thinking untouched (no extra thinking prepended)
		assert.Equal(t, "redacted_thinking", parsed.Get("messages.9.content.0.type").String())
		assert.Equal(t, "text", parsed.Get("messages.9.content.1.type").String())
	})

	t.Run("skips when thinking disabled via -none or explicit disabled", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			mdl  string
			body string
		}{
			{
				name: "none suffix",
				mdl:  "deepseek-flash-none",
				body: `{"model":"deepseek-flash-none","max_tokens":64,"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"text","text":"ok"}]}]}`,
			},
			{
				name: "explicit disabled",
				mdl:  "deepseek-flash",
				body: `{"model":"deepseek-flash","max_tokens":64,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"text","text":"ok"}]}]}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := &dto.ClaudeRequest{}
				require.NoError(t, common.UnmarshalJsonStr(tc.body, req))
				info := &relaycommon.RelayInfo{
					OriginModelName: tc.mdl,
					RelayFormat:     types.RelayFormatClaude,
					ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: tc.mdl},
				}
				converted, err := (&Adaptor{}).ConvertClaudeRequest(nil, info, req)
				require.NoError(t, err)
				wire, err := common.Marshal(converted)
				require.NoError(t, err)
				assert.Equal(t, "text", ojson.GetBytes(wire, "messages.1.content.0.type").String())
			})
		}
	})
}
