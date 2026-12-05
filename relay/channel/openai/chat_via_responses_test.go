package openai

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newResponsesChatTestContext(t *testing.T, body string, isStream bool) (*gin.Context, *httptest.ResponseRecorder, *http.Response, *relaycommon.RelayInfo) {
	t.Helper()
	require.NoError(t, i18n.Init())

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, "responses-test")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta:        &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"},
		IsStream:           isStream,
		RelayFormat:        types.RelayFormatOpenAI,
		ShouldIncludeUsage: true,
		DisablePing:        true,
	}
	return c, recorder, resp, info
}

func TestOaiResponsesToChatStreamHandlerConvertsSSEOrderAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"q\":\"x\"}"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)

	usage, err := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 2, usage.PromptTokens)
	require.Equal(t, 3, usage.CompletionTokens)
	require.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	require.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	require.Contains(t, got, `"role":"assistant"`)
	require.Contains(t, got, `"content":"hello"`)
	require.Contains(t, got, `"name":"lookup"`)
	require.Contains(t, got, `"arguments":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `"finish_reason":"tool_calls"`)
	require.Contains(t, got, `"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5`)
	require.Contains(t, got, `data: [DONE]`)
	requireOrderedSubstrings(t, got,
		`"role":"assistant"`,
		`"content":"hello"`,
		`"name":"lookup"`,
		`"arguments":"{\"q\":\"x\"}"`,
		`"finish_reason":"tool_calls"`,
		`"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5`,
		`data: [DONE]`,
	)
}

func TestOaiResponsesToChatStreamHandlerConvertsClaudeSSETerminalsAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	info.RelayFormat = types.RelayFormatClaude

	usage, err := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	assert.Equal(t, 2, usage.PromptTokens)
	assert.Equal(t, 3, usage.CompletionTokens)
	assert.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	assert.Equal(t, 1, strings.Count(got, "event: message_start\n"))
	assert.Equal(t, 1, strings.Count(got, "event: content_block_stop\n"))
	assert.Equal(t, 1, strings.Count(got, "event: message_delta\n"))
	assert.Equal(t, 1, strings.Count(got, "event: message_stop\n"))

	messageDeltaFrame := ""
	for frame := range strings.SplitSeq(got, "\n\n") {
		if strings.HasPrefix(frame, "event: message_delta\n") {
			messageDeltaFrame = frame
			break
		}
	}
	require.NotEmpty(t, messageDeltaFrame)
	assert.Contains(t, messageDeltaFrame, `"type":"message_delta"`)
	assert.Contains(t, messageDeltaFrame, `"stop_reason":"end_turn"`)
	assert.Contains(t, messageDeltaFrame, `"input_tokens":2`)
	assert.Contains(t, messageDeltaFrame, `"output_tokens":3`)
	requireOrderedSubstrings(t, got,
		"event: message_start\n",
		"event: content_block_stop\n",
		"event: message_delta\n",
		"event: message_stop\n",
	)
}

func TestOaiResponsesToChatBufferedStreamHandlerReturnsJSONFromSSE(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	body := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"buffered text"}`,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"q\":\"x\"}"}`,
		`data: {"type":"response.done","response":{"model":"gpt-test","status":"completed","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, false)

	usage, err := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 3, usage.TotalTokens)

	got := recorder.Body.String()
	require.NotContains(t, got, `data:`)
	require.Contains(t, got, `"object":"chat.completion"`)
	require.Contains(t, got, `"content":"buffered text"`)
	require.Contains(t, got, `"name":"lookup"`)
	require.Contains(t, got, `"arguments":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `"finish_reason":"tool_calls"`)
}

func TestOaiResponsesToChatBufferedStreamHandlerPreservesInterleavedClaudeContent(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	body := strings.Join([]string{
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
		`data: {"type":"response.reasoning_summary_text.delta","output_index":0,"item_id":"rs_1","delta":"**Planning file inspection**"}`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		`data: {"type":"response.output_text.delta","output_index":1,"item_id":"msg_1","delta":"I’ll inspect the starter repository."}`,
		`data: {"type":"response.output_item.added","output_index":2,"item":{"type":"reasoning","id":"rs_2","summary":[]}}`,
		`data: {"type":"response.reasoning_summary_text.delta","output_index":2,"item_id":"rs_2","delta":"**Clarifying environment task requirements**"}`,
		`data: {"type":"response.output_item.added","output_index":3,"item":{"type":"message","id":"msg_2","role":"assistant","content":[]}}`,
		`data: {"type":"response.output_text.delta","output_index":3,"item_id":"msg_2","delta":"What would you like me to build?"}`,
		`data: {"type":"response.done","response":{"id":"resp_1","model":"gpt-test","status":"completed","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, false)
	info.RelayFormat = types.RelayFormatClaude

	usage, apiErr := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 3, usage.TotalTokens)

	var claudeResponse dto.ClaudeResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &claudeResponse))
	require.Len(t, claudeResponse.Content, 4)
	assert.Equal(t, []string{"thinking", "text", "thinking", "text"}, []string{
		claudeResponse.Content[0].Type,
		claudeResponse.Content[1].Type,
		claudeResponse.Content[2].Type,
		claudeResponse.Content[3].Type,
	})
	require.NotNil(t, claudeResponse.Content[0].Thinking)
	require.NotNil(t, claudeResponse.Content[2].Thinking)
	assert.Equal(t, "**Planning file inspection**", *claudeResponse.Content[0].Thinking)
	assert.Equal(t, "I’ll inspect the starter repository.", claudeResponse.Content[1].GetText())
	assert.Equal(t, "**Clarifying environment task requirements**", *claudeResponse.Content[2].Thinking)
	assert.Equal(t, "What would you like me to build?", claudeResponse.Content[3].GetText())
}

func TestOaiChatToResponsesStreamHandlerConvertsSSEOrderAndUsage(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"role":"assistant"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"q\":\"x\"}"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	usage, err := OaiChatToResponsesStreamHandler(c, info, resp)
	require.Nil(t, err)
	require.NotNil(t, usage)
	require.Equal(t, 2, usage.PromptTokens)
	require.Equal(t, 3, usage.CompletionTokens)
	require.Equal(t, 5, usage.TotalTokens)

	got := recorder.Body.String()
	require.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
	require.Contains(t, got, `event: response.created`)
	require.Contains(t, got, `event: response.output_text.delta`)
	require.Contains(t, got, `"delta":"hello"`)
	require.Contains(t, got, `event: response.function_call_arguments.delta`)
	require.Contains(t, got, `"delta":"{\"q\":\"x\"}"`)
	require.Contains(t, got, `event: response.completed`)
	require.Contains(t, got, `"input_tokens":2`)
	require.Contains(t, got, `"output_tokens":3`)
	requireOrderedSubstrings(t, got,
		`event: response.created`,
		`event: response.output_item.added`,
		`event: response.output_text.delta`,
		`event: response.output_item.added`,
		`event: response.function_call_arguments.delta`,
		`event: response.output_text.done`,
		`event: response.function_call_arguments.done`,
		`event: response.completed`,
	)
}

func TestOaiChatToResponsesStreamHandlerRestoresCodexCustomToolCall(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_exec","type":"function","function":{"name":"exec","arguments":"{\"input\":"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls -la\"}"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		``,
	}, "\n")

	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	tools, marshalErr := common.Marshal([]map[string]any{
		{"type": "custom", "name": "exec", "description": "Run a shell command", "format": map[string]any{"type": "text"}},
	})
	require.NoError(t, marshalErr)
	converted, convertErr := service.ConvertRequestByID(c, info, relayconvert.ConverterOpenAIResponsesToOpenAIChat, &dto.OpenAIResponsesRequest{
		Model: "gpt-test",
		Input: []byte(`"list files"`),
		Tools: tools,
	})
	require.NoError(t, convertErr)
	chatRequest, ok := converted.Value.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Len(t, chatRequest.Tools, 1)
	assert.Equal(t, "function", chatRequest.Tools[0].Type)
	assert.Equal(t, "exec", chatRequest.Tools[0].Function.Name)

	_, err := OaiChatToResponsesStreamHandler(c, info, resp)
	require.Nil(t, err)

	got := recorder.Body.String()
	assert.NotContains(t, got, `event: response.function_call_arguments`)
	assert.Contains(t, got, `"delta":"ls -la"`)
	assert.Contains(t, got, `"input":"ls -la"`)
	requireOrderedSubstrings(t, got,
		`event: response.output_item.added`,
		`"type":"custom_tool_call"`,
		`event: response.custom_tool_call_input.delta`,
		`event: response.custom_tool_call_input.done`,
		`event: response.output_item.done`,
		`event: response.completed`,
		`"type":"custom_tool_call"`,
	)
}

func requireOrderedSubstrings(t *testing.T, s string, parts ...string) {
	t.Helper()

	offset := 0
	for _, part := range parts {
		idx := strings.Index(s[offset:], part)
		require.NotEqualf(t, -1, idx, "missing %q after byte offset %d", part, offset)
		offset += idx + len(part)
	}
}

func TestResponsesPreludeErrorHandling(t *testing.T) {
	for _, tc := range []struct {
		frame    string
		status   int
		overload bool
	}{
		{`{"type":"error","error":{"message":"Our servers are currently OVERLOADED. Please try again later."}}`, 503, true},
		{`{"error":{"message":"Our servers are overloaded"}}`, 503, true},
		{`{"type":"response.failed","response":{"error":{"message":"Too many concurrent requests"}}}`, 503, true},
		{`{"type":"response.failed","error":{},"response":{"error":{"code":"server_is_overloaded"}}}`, 503, true},
		{`{"type":"response.failed","error":{"code":""},"response":{"error":{"code":"server_is_overloaded"}}}`, 503, true},
		{`{"type":"response.error","error":{"type":"server_error","message":"Server capacity exhausted; try again later"}}`, 503, true},
		{`{"type":"response.done","response":{"status":"failed","error":{"code":"slow_down"}}}`, 503, true},
		{`{"type":"error","code":"slow_down"}`, 503, true},
		{`{"type":"error","error":{"type":"overloaded_error"}}`, 503, true},
		{`{"type":"error","error":{"code":"server_is_overloaded"}}`, 503, true},
		{`{"type":"error","error":{"code":"service_unavailable_error"}}`, 503, true},
		{`{"type":"error","error":{"code":"rate_limit_exceeded","message":"Your usage limit was reached. Try again later."}}`, 429, false},
		{`{"type":"error","error":{"type":"rate_limit_exceeded","message":"Daily quota reached"}}`, 429, false},
		{`{"type":"response.failed","response":{"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"context too long"}}}`, 400, false},
		{`{"type":"response.failed","response":{"id":"first","status":"failed","usage":null,"error":{"code":"server_error","message":"sensitive upstream detail"}}}`, 502, false},
	} {
		t.Run(tc.frame, func(t *testing.T) {
			body := ": keepalive\n\ndata: {\"type\":\"response.metadata\"}\n\nevent: error\ndata: " + tc.frame + "\n\n"
			c, w, resp, info := newResponsesChatTestContext(t, body, true)
			handler := OaiResponsesStreamHandler
			if !tc.overload {
				usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
				require.Nil(t, apiErr)
				require.NotNil(t, usage)
				assert.Equal(t, http.StatusOK, w.Code)
				assert.Equal(t, body, w.Body.String())
				assert.Equal(t, string(relaycommon.ResponseOutcomeFailed), info.StreamStatus.ResponseOutcome())
				// Converted clients still receive the upstream error as HTTP.
				handler = OaiResponsesToChatStreamHandler
				c, w, resp, info = newResponsesChatTestContext(t, body, true)
			}
			reader, writer := io.Pipe()
			resp.Body = reader
			t.Cleanup(func() { writer.Close() })
			sent := make(chan error, 1)
			go func() {
				_, err := io.WriteString(writer, body)
				sent <- err
			}()
			// The upstream keeps the connection open after the error event.
			usage, apiErr := handler(c, info, resp)
			require.NoError(t, <-sent)
			_, err := io.WriteString(writer, "late output")
			assert.ErrorIs(t, err, io.ErrClosedPipe)
			require.NotNil(t, apiErr)
			assert.Nil(t, usage)
			assert.Equal(t, tc.status, apiErr.StatusCode)
			assert.Equal(t, tc.overload, apiErr.GetErrorCode() == service.ErrorCodePreOutputOverload)
			assert.Equal(t, !tc.overload, types.IsSkipRetryError(apiErr))
			assert.False(t, c.Writer.Written())
			assert.Empty(t, w.Body.String())
		})
	}
}

func largeResponsesPreludeOverloadBody() string {
	filler := strings.Repeat("x", 52<<10)
	var body strings.Builder
	for _, event := range []string{
		fmt.Sprintf(`{"type":"response.created","response":{"id":"resp_1","model":"gpt-test","status":"in_progress"},"metadata":"%s"}`, filler),
		fmt.Sprintf(`{"type":"response.in_progress","response":{"id":"resp_1","model":"gpt-test","status":"in_progress"},"metadata":"%s"}`, filler),
		fmt.Sprintf(`{"type":"response.metadata","metadata":"%s"}`, filler),
		fmt.Sprintf(`{"type":"codex.rate_limits","rate_limits":"%s"}`, filler),
	} {
		body.WriteString("data: ")
		body.WriteString(event)
		body.WriteString("\n\n")
	}
	body.WriteString(`event: response.failed`)
	body.WriteString("\n")
	body.WriteString(`data: {"type":"response.failed","sequence_number":3,"response":{"status":"failed","error":{"code":"server_is_overloaded","message":"server overloaded"}}}`)
	body.WriteString("\n\n")
	return body.String()
}

func TestLargeResponsesPreludeOverloadIsRetryableBeforeOutput(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	body := largeResponsesPreludeOverloadBody()
	require.Greater(t, len(body), 200<<10)
	require.Less(t, len(body), helper.ResponsesPreludeBudget)

	tests := []struct {
		name       string
		path       string
		format     types.RelayFormat
		handler    func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
		convertReq bool
	}{
		{
			name:    "direct responses",
			path:    "/v1/responses",
			format:  types.RelayFormatOpenAIResponses,
			handler: OaiResponsesStreamHandler,
		},
		{
			name:    "chat completions",
			path:    "/v1/chat/completions",
			format:  types.RelayFormatOpenAI,
			handler: OaiResponsesToChatStreamHandler,
		},
		{
			name:       "claude messages",
			path:       "/v1/messages",
			format:     types.RelayFormatClaude,
			handler:    OaiResponsesToChatStreamHandler,
			convertReq: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil)
			info.RelayFormat = tc.format
			if tc.convertReq {
				_, err := service.ConvertRequestByID(c, info, relayconvert.ConverterClaudeMessagesToOpenAIResponses, &dto.ClaudeRequest{
					Model:    "gpt-test",
					Messages: []dto.ClaudeMessage{{Role: "user", Content: "hello"}},
				})
				require.NoError(t, err)
			}

			usage, apiErr := tc.handler(c, info, resp)
			assert.Nil(t, usage)
			require.NotNil(t, apiErr)
			assert.Equal(t, service.ErrorCodePreOutputOverload, apiErr.GetErrorCode())
			assert.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
			assert.False(t, info.ResponsesOutputCommitted)
			assert.False(t, c.Writer.Written())
			assert.Empty(t, recorder.Body.String())
			assert.Equal(t, "retry", service.DecideRelayRetry(c, apiErr, 1).Action)
		})
	}
}

func TestResponsesPreludeExceedingBudgetCommitsSafely(t *testing.T) {
	filler := strings.Repeat("x", helper.ResponsesPreludeBudget+32<<10)
	body := `data: {"type":"response.created","metadata":"` + filler + `"}` + "\n\n"
	c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
	_, apiErr := OaiResponsesStreamHandler(c, info, resp)

	require.Nil(t, apiErr)
	assert.True(t, info.ResponsesOutputCommitted)
	assert.True(t, c.Writer.Written())
	assert.Greater(t, recorder.Body.Len(), helper.ResponsesPreludeBudget)
	assert.Contains(t, recorder.Body.String(), `"type":"response.created"`)
}

func TestResponsesCompatibilityFramesHaveWireDelimiters(t *testing.T) {
	frames := []string{`data: {"type":"response.created","response":{"id":"resp_1"}}`, `data: {"type":"response.output_text.delta","delta":"one"}`, `data: {"type":"response.completed","response":{"status":"completed"}}`}
	c, w, resp, info := newResponsesChatTestContext(t, strings.Join(frames, "\n"), true)
	_, err := OaiResponsesStreamHandler(c, info, resp)
	require.Nil(t, err)
	assert.Equal(t, strings.Join(frames, "\n\n")+"\n\n", w.Body.String())
}

func TestBufferedResponsesConvertersReturnFailures(t *testing.T) {
	t.Run("error envelope on HTTP 200", func(t *testing.T) {
		c, w, resp, info := newResponsesChatTestContext(t, `data: {"error":{"code":"rate_limit_exceeded","message":"quota exhausted"}}`+"\n\n", false)
		info.RelayFormat = types.RelayFormatOpenAIResponses
		info.UpstreamIsStream = true
		_, err := OaiChatToResponsesStreamHandler(c, info, resp)
		require.NotNil(t, err)
		assert.Equal(t, http.StatusTooManyRequests, err.StatusCode)
		assert.Empty(t, w.Body.String())
	})
	t.Run("timeout after partial output", func(t *testing.T) {
		old := constant.StreamingTimeout
		constant.StreamingTimeout = 1
		t.Cleanup(func() { constant.StreamingTimeout = old })
		c, w, resp, info := newResponsesChatTestContext(t, "", false)
		r, writer := io.Pipe()
		defer writer.Close()
		resp.Body = r
		go func() {
			_, _ = io.WriteString(writer, `data: {"type":"response.output_text.delta","delta":"partial"}`+"\n\n")
		}()
		_, err := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
		require.NotNil(t, err)
		assert.Equal(t, http.StatusGatewayTimeout, err.StatusCode)
		assert.Empty(t, w.Body.String())
	})
}
