package advancedcustom

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func claudeToResponsesRouteInfo(tokenID int) *dto.AdvancedCustomConfig {
	return &dto.AdvancedCustomConfig{
		Routes: []dto.AdvancedCustomRoute{
			{
				IncomingPath:        "/v1/messages",
				UpstreamPath:        "/v1/responses",
				Converter:           relayconvert.ConverterClaudeMessagesToOpenAIResponses,
				ForceUpstreamStream: true,
				ForceStoreFalse:     true,
			},
		},
	}
}

func TestClaudeToResponsesSessionAffinity_Tier1ExplicitHeaderAndTenantIsolation(t *testing.T) {
	cfg := claudeToResponsesRouteInfo(1)

	run := func(tokenID int, headerName, headerVal string) (string, string) {
		adaptor := &Adaptor{}
		info := advancedCustomRelayInfo(cfg)
		info.TokenId = tokenID
		info.OriginModelName = "gpt-6.2-sol"
		c := advancedCustomGinContext("/v1/messages")
		if headerName != "" {
			c.Request.Header.Set(headerName, headerVal)
		}

		converted, err := adaptor.ConvertClaudeRequest(c, info, &dto.ClaudeRequest{
			Model:    "gpt-6.2-sol",
			Messages: []dto.ClaudeMessage{{Role: "user", Content: "hi"}},
		})
		require.NoError(t, err)
		respReq := converted.(*dto.OpenAIResponsesRequest)

		hdr := http.Header{}
		require.NoError(t, adaptor.SetupRequestHeader(c, &hdr, info))

		var cacheKey string
		require.NoError(t, json.Unmarshal(respReq.PromptCacheKey, &cacheKey))
		return cacheKey, hdr.Get("session_id")
	}

	k1, h1 := run(42, "X-Claude-Code-Session-Id", "sess-abc-123")
	k2, h2 := run(42, "X-Claude-Code-Session-Id", "sess-abc-123")
	kOtherToken, _ := run(99, "X-Claude-Code-Session-Id", "sess-abc-123")
	kOtherSess, _ := run(42, "X-Claude-Code-Session-Id", "sess-xyz-999")

	assert.Len(t, k1, 36)
	assert.Equal(t, k1, h1, "session_id header must match prompt_cache_key")
	assert.Equal(t, k1, k2, "same token + header must produce identical session UUID")
	assert.Equal(t, h1, h2)
	assert.NotEqual(t, k1, kOtherToken, "different tokens must not collide")
	assert.NotEqual(t, k1, kOtherSess, "different sessions must produce distinct UUIDs")
}

func TestClaudeToResponsesSessionAffinity_Tier2MetadataUserID(t *testing.T) {
	cfg := claudeToResponsesRouteInfo(1)

	run := func(metaUserID string, msgs []dto.ClaudeMessage) (string, string) {
		adaptor := &Adaptor{}
		info := advancedCustomRelayInfo(cfg)
		info.TokenId = 126
		info.OriginModelName = "gpt-6.2-sol"
		c := advancedCustomGinContext("/v1/messages")
		metaRaw, err := json.Marshal(map[string]string{"user_id": metaUserID})
		require.NoError(t, err)

		converted, err := adaptor.ConvertClaudeRequest(c, info, &dto.ClaudeRequest{
			Model:    "gpt-6.2-sol",
			Messages: msgs,
			Metadata: metaRaw,
		})
		require.NoError(t, err)
		respReq := converted.(*dto.OpenAIResponsesRequest)

		hdr := http.Header{}
		require.NoError(t, adaptor.SetupRequestHeader(c, &hdr, info))
		var cacheKey string
		require.NoError(t, json.Unmarshal(respReq.PromptCacheKey, &cacheKey))
		return cacheKey, hdr.Get("session_id")
	}

	// Legacy Claude Code metadata.user_id format across two turns
	uid := "user_0123456789abcdef_account_aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee_session_11111111-2222-3333-4444-555555555555"
	kTurn1, hTurn1 := run(uid, []dto.ClaudeMessage{{Role: "user", Content: "turn 1"}})
	kTurn2, hTurn2 := run(uid, []dto.ClaudeMessage{
		{Role: "user", Content: "turn 1"},
		{Role: "assistant", Content: "reply 1"},
		{Role: "user", Content: "turn 2"},
	})
	assert.Len(t, kTurn1, 36)
	assert.Equal(t, kTurn1, hTurn1)
	assert.Equal(t, kTurn1, kTurn2)
	assert.Equal(t, hTurn1, hTurn2)

	// JSON-encoded metadata.user_id format
	jsonUID := `{"device_id":"dev-1","account_uuid":"acc-1","session_id":"sess-json-1"}`
	kJSON1, _ := run(jsonUID, []dto.ClaudeMessage{{Role: "user", Content: "first"}})
	kJSON2, _ := run(jsonUID, []dto.ClaudeMessage{{Role: "user", Content: "different turn"}})
	assert.Equal(t, kJSON1, kJSON2)
	assert.NotEqual(t, kTurn1, kJSON1)
}

func TestClaudeToResponsesSessionAffinity_Tier3StatelessPrefixMultiTurnAndBillingHeaderStripping(t *testing.T) {
	cfg := claudeToResponsesRouteInfo(1)

	run := func(tokenID int, sys any, msgs []dto.ClaudeMessage) (string, string) {
		adaptor := &Adaptor{}
		info := advancedCustomRelayInfo(cfg)
		info.TokenId = tokenID
		info.OriginModelName = "gpt-6.2-sol"
		c := advancedCustomGinContext("/v1/messages")

		converted, err := adaptor.ConvertClaudeRequest(c, info, &dto.ClaudeRequest{
			Model:    "gpt-6.2-sol",
			System:   sys,
			Messages: msgs,
		})
		require.NoError(t, err)
		respReq := converted.(*dto.OpenAIResponsesRequest)

		hdr := http.Header{}
		require.NoError(t, adaptor.SetupRequestHeader(c, &hdr, info))
		var cacheKey string
		require.NoError(t, json.Unmarshal(respReq.PromptCacheKey, &cacheKey))
		return cacheKey, hdr.Get("session_id")
	}

	sysTurn1 := []map[string]any{
		{"type": "text", "text": "x-anthropic-billing-header: cc_version=2.1.235; cch=aaaa1111;"},
		{"type": "text", "text": "You are a helpful coding assistant.", "cache_control": map[string]any{"type": "ephemeral"}},
	}
	sysTurn2 := []map[string]any{
		{"type": "text", "text": "x-anthropic-billing-header: cc_version=2.1.235; cch=bbbb2222;"},
		{"type": "text", "text": "You are a helpful coding assistant."},
	}

	k1, h1 := run(126, sysTurn1, []dto.ClaudeMessage{
		{Role: "user", Content: []map[string]any{{"type": "text", "text": "Fix the bug in main.go", "cache_control": map[string]any{"type": "ephemeral"}}}},
	})
	k2, h2 := run(126, sysTurn2, []dto.ClaudeMessage{
		{Role: "user", Content: []map[string]any{{"type": "text", "text": "Fix the bug in main.go"}}},
		{Role: "assistant", Content: "Sure, looking at main.go..."},
		{Role: "user", Content: "Now add unit tests."},
	})
	kNewConv, _ := run(126, sysTurn2, []dto.ClaudeMessage{
		{Role: "user", Content: "Start a completely different task"},
	})
	kOtherUser, _ := run(200, sysTurn1, []dto.ClaudeMessage{
		{Role: "user", Content: []map[string]any{{"type": "text", "text": "Fix the bug in main.go"}}},
	})

	assert.Len(t, k1, 36)
	assert.Equal(t, k1, h1)
	assert.Equal(t, k1, k2, "multi-turn with changing billing header and cache_control must keep same session UUID")
	assert.Equal(t, h1, h2)
	assert.NotEqual(t, k1, kNewConv, "new conversation with different first user message must get a new UUID")
	assert.NotEqual(t, k1, kOtherUser, "different tokens must stay isolated")
}

func TestOpenAIChatToResponsesSessionAffinity_MultiTurnPrefix(t *testing.T) {
	cfg := &dto.AdvancedCustomConfig{
		Routes: []dto.AdvancedCustomRoute{
			{
				IncomingPath:        "/v1/chat/completions",
				UpstreamPath:        "/v1/responses",
				Converter:           relayconvert.ConverterOpenAIChatToOpenAIResponses,
				ForceUpstreamStream: true,
				ForceStoreFalse:     true,
			},
		},
	}

	run := func(msgs []dto.Message) (string, string) {
		adaptor := &Adaptor{}
		info := advancedCustomRelayInfo(cfg)
		info.TokenId = 77
		info.OriginModelName = "gpt-6.2-sol"
		c := advancedCustomGinContext("/v1/chat/completions")

		converted, err := adaptor.ConvertOpenAIRequest(c, info, &dto.GeneralOpenAIRequest{
			Model:    "gpt-6.2-sol",
			Messages: msgs,
		})
		require.NoError(t, err)
		respReq := converted.(*dto.OpenAIResponsesRequest)

		hdr := http.Header{}
		require.NoError(t, adaptor.SetupRequestHeader(c, &hdr, info))
		var cacheKey string
		require.NoError(t, json.Unmarshal(respReq.PromptCacheKey, &cacheKey))
		return cacheKey, hdr.Get("session_id")
	}

	k1, h1 := run([]dto.Message{
		{Role: "system", Content: "You are a Go expert."},
		{Role: "user", Content: "Explain slices"},
	})
	k2, h2 := run([]dto.Message{
		{Role: "system", Content: "You are a Go expert."},
		{Role: "user", Content: "Explain slices"},
		{Role: "assistant", Content: "Slices wrap arrays..."},
		{Role: "user", Content: "Show append growth"},
	})

	assert.Len(t, k1, 36)
	assert.Equal(t, k1, h1)
	assert.Equal(t, k1, k2)
	assert.Equal(t, h1, h2)
}

func TestClaudeToResponsesSessionAffinity_SkippedOnChannelTest(t *testing.T) {
	cfg := claudeToResponsesRouteInfo(1)
	adaptor := &Adaptor{}
	info := advancedCustomRelayInfo(cfg)
	info.IsChannelTest = true
	info.TokenId = 1
	c := advancedCustomGinContext("/v1/messages")

	converted, err := adaptor.ConvertClaudeRequest(c, info, &dto.ClaudeRequest{
		Model:    "gpt-6.2-sol",
		Messages: []dto.ClaudeMessage{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	respReq := converted.(*dto.OpenAIResponsesRequest)
	assert.Empty(t, respReq.PromptCacheKey)

	hdr := http.Header{}
	require.NoError(t, adaptor.SetupRequestHeader(c, &hdr, info))
	assert.Empty(t, hdr.Get("session_id"))
}
