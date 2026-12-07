package zhipu_4v

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	channelconstant "github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURL(t *testing.T) {
	adaptor := Adaptor{}
	for _, base := range []struct {
		name       string
		baseURL    string
		host       string
		openAIPath string
	}{
		{"domestic coding plan", "glm-coding-plan", "open.bigmodel.cn", "/api/coding/paas/v4"},
		{"international coding plan", "glm-coding-plan-international", "api.z.ai", "/api/coding/paas/v4"},
		{"default", "", "open.bigmodel.cn", "/api/paas/v4"},
		{"custom", "https://example.com", "example.com", "/api/paas/v4"},
	} {
		t.Run(base.name, func(t *testing.T) {
			for _, endpoint := range []struct {
				name   string
				mode   int
				format types.RelayFormat
				path   string
			}{
				{"responses", relayconstant.RelayModeResponses, types.RelayFormatOpenAIResponses, "/api/v1/responses"},
				{"chat completions", relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI, base.openAIPath + "/chat/completions"},
				{"claude messages", relayconstant.RelayModeChatCompletions, types.RelayFormatClaude, "/api/anthropic/v1/messages"},
				{"embeddings", relayconstant.RelayModeEmbeddings, types.RelayFormatOpenAI, base.openAIPath + "/embeddings"},
				{"image generations", relayconstant.RelayModeImagesGenerations, types.RelayFormatOpenAI, base.openAIPath + "/images/generations"},
			} {
				t.Run(endpoint.name, func(t *testing.T) {
					info := &relaycommon.RelayInfo{
						RelayMode:   endpoint.mode,
						RelayFormat: endpoint.format,
						ChannelMeta: &relaycommon.ChannelMeta{
							ChannelType:    channelconstant.ChannelTypeZhipu_v4,
							ChannelBaseUrl: base.baseURL,
						},
					}
					rawURL, err := adaptor.GetRequestURL(info)
					require.NoError(t, err)
					parsed, err := url.Parse(rawURL)
					require.NoError(t, err)
					assert.Equal(t, "https", parsed.Scheme, rawURL)
					assert.Equal(t, base.host, parsed.Host)
					assert.Equal(t, endpoint.path, parsed.Path)
				})
			}
		})
	}
}

func TestResponsesRequest(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		accept string
	}{
		{
			name:   "JSON with explicit zero sampling",
			body:   `{"model":"glm-5.3-flash","input":"Hello","stream":false,"top_p":0}`,
			accept: "application/json",
		},
		{
			name: "SSE with reasoning and native web search",
			body: `{"model":"glm-5.3-flash","input":"Hello","stream":true,"top_p":1,"reasoning":{"effort":"high"},"tools":[{"type":"web_search"}]}`,
		},
		{
			name: "omitted optional fields",
			body: `{"model":"glm-5.3-flash","input":"Hello"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request dto.OpenAIResponsesRequest
			require.NoError(t, common.UnmarshalJsonStr(tc.body, &request))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request.Header.Set("Authorization", "Bearer client-token")
			if tc.accept != "" {
				c.Request.Header.Set("Accept", tc.accept)
			}
			info := &relaycommon.RelayInfo{
				RelayMode:   relayconstant.RelayModeResponses,
				RelayFormat: types.RelayFormatOpenAIResponses,
				IsStream:    request.IsStream(c.Request),
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:    channelconstant.ChannelTypeZhipu_v4,
					ChannelBaseUrl: "glm-coding-plan",
					ApiKey:         "test-coding-plan-key",
				},
			}
			adaptor := Adaptor{}
			adaptor.Init(info)
			converted, err := adaptor.ConvertOpenAIResponsesRequest(c, info, request)
			require.NoError(t, err)
			body, err := common.Marshal(converted)
			require.NoError(t, err)
			assert.JSONEq(t, tc.body, string(body))

			header := make(http.Header)
			require.NoError(t, adaptor.SetupRequestHeader(c, &header, info))
			assert.Equal(t, "Bearer test-coding-plan-key", header.Get("Authorization"))
			assert.Equal(t, "application/json", header.Get("Content-Type"))
			if info.IsStream {
				assert.Equal(t, "text/event-stream", header.Get("Accept"))
			} else {
				assert.Equal(t, tc.accept, header.Get("Accept"))
			}
		})
	}
}

func TestResponsesReply(t *testing.T) {
	const searchCall = `{"id":"ws_test","type":"web_search_call","status":"completed"}`
	const response = `{"id":"resp_test","object":"response","model":"glm-5.3-flash","status":"completed",` +
		`"output":[` + searchCall + `,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello"}]}],` +
		`"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15,"input_tokens_details":{"cached_tokens":3},"output_tokens_details":{"reasoning_tokens":2}}}`
	for _, tc := range []struct {
		name        string
		isStream    bool
		contentType string
		body        string
	}{
		{"JSON", false, "application/json", response},
		{"SSE", true, "text/event-stream",
			"event: response.output_item.done\ndata: " + `{"type":"response.output_item.done","output_index":0,"item":` + searchCall + "}\n\n" +
				"event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","delta":"Hello"}` + "\n\n" +
				"event: response.completed\ndata: " + `{"type":"response.completed","response":` + response + "}\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{
				RelayMode:   relayconstant.RelayModeResponses,
				RelayFormat: types.RelayFormatOpenAIResponses,
				IsStream:    tc.isStream,
				DisablePing: true,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       channelconstant.ChannelTypeZhipu_v4,
					ChannelBaseUrl:    "glm-coding-plan",
					UpstreamModelName: "glm-5.3-flash",
				},
				ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
					BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
						dto.BuildInToolWebSearch: {ToolName: dto.BuildInToolWebSearch},
					},
				},
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {tc.contentType}},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}
			adaptor := Adaptor{}
			adaptor.Init(info)
			rawUsage, apiErr := adaptor.DoResponse(c, resp, info)
			require.Nil(t, apiErr)
			usage, ok := rawUsage.(*dto.Usage)
			require.True(t, ok)
			require.NotNil(t, usage)
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tc.contentType, w.Header().Get("Content-Type"))
			assert.Equal(t, tc.body, w.Body.String())
			assert.Equal(t, 10, usage.PromptTokens)
			assert.Equal(t, 5, usage.CompletionTokens)
			assert.Equal(t, 15, usage.TotalTokens)
			assert.Equal(t, 3, usage.PromptTokensDetails.CachedTokens)
			assert.Equal(t, 2, usage.CompletionTokenDetails.ReasoningTokens)
			tools := info.ResponsesUsageInfo.BuiltInTools
			require.NotNil(t, tools[dto.BuildInToolWebSearch])
			assert.Equal(t, 1, tools[dto.BuildInToolWebSearch].CallCount)
			assert.NotContains(t, tools, "search_std")
		})
	}
}
