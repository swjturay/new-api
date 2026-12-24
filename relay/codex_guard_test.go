package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateCodexClientAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)

	allowedUAs := []string{
		"Codex Desktop/0.174.0-alpha.17 (Windows 10.0.26300; x86_64)",
		"codex-tui/0.177.0 (Ubuntu 22.4.0; x86_64)",
		"codex_vscode/0.164.0-alpha.11.1 (Windows 10.0.26200; x86_64)",
		"codex_exec/0.174.0 (Ubuntu 22.4.0; x86_64)",
		"codex_cli_rs/0.174.0",
		"codex-cli/0.174.0",
		"multica-agent-sdk/0.166.0-alpha.5.1 (Windows 10.0.26300; x86_64)",
		"T3 Code/0.167.0 (Mac OS 27.2.1; arm64) unknown (codex_exec; 0.167.0)",
		"Antigravity/0.179.0-alpha.5.1 (Mac OS 27.0.1; arm64) dumb (Antigravity; 1.0.6)",
		"Antigravity/0.179.0 (Windows 10.0.26300; x86_64) unknown (Antigravity; 1.0.6)",
	}
	for _, ua := range allowedUAs {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Request.Header.Set("User-Agent", ua)
		info := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelSetting: dto.ChannelSettings{CodexClientOnly: true},
			},
		}
		assert.Nil(t, ValidateCodexClientAccess(c, info), "expected allowed UA: %s", ua)
	}

	blockedUAs := []string{
		"",
		"Go-http-client/1.1",
		"opencode/latest/2.3.2/cli",
		"claude-cli/2.1.337 (external, cli)",
		"ZCode/4.2.0 ai-sdk/provider-utils/4.0.39",
		"antigravity/hub/2.39.0",
		"Antigravity/1.0.6",
		"deepseek-harness/0.2.2-rc.5",
		"python-requests/2.34.2",
		"Python-urllib/3.11",
		"Agents/JavaScript 0.2.1",
		"curl/8.23.0",
		"node",
	}
	for _, ua := range blockedUAs {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		if ua != "" {
			c.Request.Header.Set("User-Agent", ua)
		}
		info := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelSetting: dto.ChannelSettings{CodexClientOnly: true},
			},
		}
		apiErr := ValidateCodexClientAccess(c, info)
		require.NotNil(t, apiErr, "expected blocked UA: %q", ua)
		assert.Equal(t, http.StatusForbidden, apiErr.StatusCode, "UA=%q", ua)
		assert.True(t, types.IsSkipRetryError(apiErr), "UA=%q", ua)
	}

	// Admin channel test is exempted even with empty/Go UA.
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set("User-Agent", "Go-http-client/1.1")
	infoTest := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CodexClientOnly: true},
		},
	}
	assert.Nil(t, ValidateCodexClientAccess(c, infoTest))

	// Disabled setting allows all UAs.
	infoOff := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CodexClientOnly: false},
		},
	}
	assert.Nil(t, ValidateCodexClientAccess(c, infoOff))
}

func TestValidateResponsesPreflight(t *testing.T) {
	newInfo := func(mode int) *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{
			RelayMode:               mode,
			RelayFormat:             types.RelayFormatOpenAIResponses,
			FinalRequestRelayFormat: types.RelayFormatOpenAIResponses,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelSetting: dto.ChannelSettings{ResponsesPreflightValidation: true},
			},
		}
	}

	validBodies := []string{
		`{"model":"gpt-6.2-sol","input":"hello"}`,
		`{"model":"gpt-6.2-sol","reasoning":{"effort":"xhigh"},"input":[{"type":"additional_tools","tools":[]},{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},{"type":"reasoning","id":"rs_123","summary":[{"type":"summary_text","text":"thought"}]},{"type":"mcp_call","id":"mcp_1","name":"foo"},{"type":"local_shell_call","id":"lsc_1"},{"type":"web_search_call","id":"ws_1"},{"type":"image_generation_call","id":"ig_1"}]}`,
		`{"model":"gpt-6.2-sol","reasoning":{"effort":"max"},"input":[{"type":"reasoning","id":"rs_empty","content":[]}]}`,
		`{"model":"gpt-6.3-astra","reasoning":{"effort":"ultra"},"input":"hi"}`,
		`{"model":"gpt-6.3-astra","reasoning":{"effort":"persistent"},"input":"hi"}`,
		`{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"},"input":"hi"}`,
	}
	for _, body := range validBodies {
		assert.Nil(t, ValidateResponsesPreflight(newInfo(relayconstant.RelayModeResponses), []byte(body)), "expected valid body: %s", body)
	}

	invalidCases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "reasoning non-empty content array",
			body: `{"model":"gpt-6.2-sol","input":[{"type":"reasoning","id":"rs_1","content":[{"type":"reasoning_text","text":"bad"}]}]}`,
			want: "input[0].content",
		},
		{
			name: "reasoning id without rs prefix",
			body: `{"model":"gpt-6.2-astra","input":[{"type":"reasoning","id":"chatcmpl-123_reasoning_0"}]}`,
			want: "begins with 'rs'",
		},
		{
			name: "mcp_call id without mcp prefix",
			body: `{"model":"gpt-6-astra","input":[{"type":"mcp_call","id":"call_dc03520739d2455685d15353"}]}`,
			want: "begins with 'mcp'",
		},
		{
			name: "invalid item type local_shell",
			body: `{"model":"gpt-6.2-sol","input":[{"type":"local_shell"}]}`,
			want: "unsupported item type",
		},
		{
			name: "invalid reasoning effort",
			body: `{"model":"gpt-6.2-sol","reasoning":{"effort":"turbo"},"input":"hi"}`,
			want: "reasoning.effort",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			apiErr := ValidateResponsesPreflight(newInfo(relayconstant.RelayModeResponses), []byte(tc.body))
			require.NotNil(t, apiErr)
			assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
			assert.True(t, types.IsSkipRetryError(apiErr))
			assert.Contains(t, apiErr.Error(), tc.want)
		})
	}

	// Compact endpoint is exempted from turn-only preflight validation.
	assert.Nil(t, ValidateResponsesPreflight(
		newInfo(relayconstant.RelayModeResponsesCompact),
		[]byte(`{"model":"gpt-6.2-sol","input":[{"type":"local_shell"}]}`),
	))
}
