package router

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	capacityFrame = "event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"Our servers are currently overloaded. Please try again later.\"},\"sequence_number\":3}\n\n"
	answerObject  = `{"object":"response","id":"%s","model":"gpt-4o","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}],"usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110}}`
)

var responsesTestChannelID atomic.Int32

func responsesPrelude(id string) string {
	return ": heartbeat\r\n\r\n" + fmt.Sprintf("event: response.created\r\ndata: {\"type\":\"response.created\",\"response\":{\"id\":%q}}\r\n\r\n", id) +
		"event: response.in_progress\ndata: {\"type\":\"response.in_progress\"}\n\n" +
		"event: codex.rate_limits\ndata: {\"type\":\"codex.rate_limits\"}\n\n"
}

func largeResponsesPrelude(id string) string {
	filler := strings.Repeat("x", 52<<10)
	return ": heartbeat\r\n\r\n" +
		fmt.Sprintf("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":%q},\"metadata\":%q}\n\n", id, filler) +
		fmt.Sprintf("event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"metadata\":%q}\n\n", filler) +
		fmt.Sprintf("event: response.metadata\ndata: {\"type\":\"response.metadata\",\"metadata\":%q}\n\n", filler) +
		fmt.Sprintf("event: codex.rate_limits\ndata: {\"type\":\"codex.rate_limits\",\"rate_limits\":%q}\n\n", filler)
}

func responsesAnswer(id string) string {
	return responsesPrelude(id) + "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"answer\"}\n\n" +
		fmt.Sprintf("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", fmt.Sprintf(answerObject, id))
}

type responsesTestGateway struct {
	engine  *gin.Engine
	client  *http.Client
	ids     []int
	session string
}

func newResponsesTestGateway(t *testing.T, count int) *responsesTestGateway {
	t.Helper()
	// This fixture restores the shared Redis configuration at teardown.
	// Keep detached performance sampling outside the lifetime of these tests.
	metrics := perf_metrics_setting.GetSetting().Enabled
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"perf_metrics_setting.enabled": "false"}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"perf_metrics_setting.enabled": strconv.FormatBool(metrics)}))
	})
	engine, _ := newRelayTestGateway(t)
	retries, autoBan, logErrors := common.RetryTimes, common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled
	common.RetryTimes, common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = 0, true, true
	t.Cleanup(func() {
		common.RetryTimes, common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = retries, autoBan, logErrors
	})
	ranges := operation_setting.AutomaticDisableStatusCodeRanges
	require.NoError(t, operation_setting.AutomaticDisableStatusCodesFromString("503,529"))
	t.Cleanup(func() { operation_setting.AutomaticDisableStatusCodeRanges = ranges })
	client, err := service.GetHttpClientWithProxySettings("", dto.ChannelSettings{})
	require.NoError(t, err)
	transport := client.Transport
	t.Cleanup(func() { client.Transport = transport })
	h := &responsesTestGateway{engine: engine, client: client}
	for i := range count {
		id := 10000 + int(responsesTestChannelID.Add(1))
		ch := model.Channel{Id: id, Name: "CPR", Type: constant.ChannelTypeAdvancedCustom, BaseURL: common.GetPointer(fmt.Sprintf("https://ch-%d.invalid", i)), Key: "test", Models: "gpt-4o", Group: "default", Status: common.ChannelStatusEnabled, AutoBan: common.GetPointer(1), Priority: common.GetPointer(int64(count - i))}
		ch.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{
			{IncomingPath: "/v1/responses", UpstreamPath: "/responses"},
			{IncomingPath: "/v1/messages", UpstreamPath: "/responses", Converter: relayconvert.ConverterClaudeMessagesToOpenAIResponses, ForceUpstreamStream: true},
			{IncomingPath: "/v1/chat/completions", UpstreamPath: "/responses", Converter: relayconvert.ConverterOpenAIChatToOpenAIResponses, ForceUpstreamStream: true},
		}}})
		require.NoError(t, ch.Insert())
		h.ids = append(h.ids, id)
	}
	h.session = fmt.Sprintf("session-%d", h.ids[0])
	model.InitChannelCache()
	return h
}

func (h *responsesTestGateway) request(path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Id", h.session)
	req.Header.Set("Accept-Language", "en")
	w := httptest.NewRecorder()
	h.engine.ServeHTTP(w, req)
	return w
}

func TestResponsesPreludeFailover(t *testing.T) {
	for _, tc := range []struct {
		path     string
		stream   bool
		expected string
	}{
		{"/responses", true, "event: response.completed"},
		{"/messages", true, "event: message_stop"},
		{"/v1/messages", false, "content.0.text"},
		{"/chat/completions", true, "data: [DONE]"},
		{"/v1/chat/completions", false, "choices.0.message.content"},
	} {
		t.Run(fmt.Sprintf("%s/stream=%t", tc.path, tc.stream), func(t *testing.T) {
			h := newResponsesTestGateway(t, 2)
			var calls []string
			h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.URL.Host)
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("X-Codex-Turn-State", r.URL.Host)
				if r.URL.Host == "ch-0.invalid" {
					io.WriteString(w, responsesPrelude("failed-id")+capacityFrame)
					return
				}
				io.WriteString(w, responsesAnswer(h.session))
			})
			body := fmt.Sprintf(`{"model":"gpt-4o","stream":%t,"messages":[{"role":"user","content":"hello"}],"max_tokens":50,"input":"hello"}`, tc.stream)
			w := h.request(tc.path, body, relayTestToken)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, []string{"ch-0.invalid", "ch-1.invalid"}, calls)
			assert.NotContains(t, w.Body.String(), "failed-id")
			assert.NotContains(t, w.Body.String(), "overloaded")
			if tc.stream {
				assert.Contains(t, w.Header().Get("Content-Type"), "text/event-stream")
				assert.Contains(t, w.Body.String(), tc.expected)
				assert.Contains(t, w.Body.String(), "answer")
				assert.Equal(t, []string{"ch-1.invalid"}, w.Header().Values("X-Codex-Turn-State"))
			} else {
				assert.True(t, gjson.ValidBytes(w.Body.Bytes()))
				assert.Equal(t, "answer", gjson.GetBytes(w.Body.Bytes(), tc.expected).String())
			}
			if tc.path == "/responses" {
				assert.Equal(t, responsesAnswer(h.session), w.Body.String())
			}
			var logs []model.Log
			require.NoError(t, model.LOG_DB.Order("id").Find(&logs).Error)
			require.Len(t, logs, 2)
			assert.Equal(t, model.LogTypeError, logs[0].Type)
			assert.Equal(t, h.ids[0], logs[0].ChannelId)
			assert.Equal(t, model.LogTypeConsume, logs[1].Type)
			assert.Equal(t, h.ids[1], logs[1].ChannelId)
			assert.Equal(t, 100, logs[1].PromptTokens)
			assert.Equal(t, 10, logs[1].CompletionTokens)
			var first model.Channel
			require.NoError(t, model.DB.First(&first, h.ids[0]).Error)
			assert.Equal(t, common.ChannelStatusEnabled, first.Status)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			path := tc.path
			if !strings.HasPrefix(path, "/v1/") {
				path = "/v1" + path
			}
			c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			c.Request.Header.Set("X-Session-Id", h.session)
			id, found := service.GetPreferredChannelByAffinity(c, "gpt-4o", "default")
			require.True(t, found)
			assert.Equal(t, h.ids[1], id)
			h.session += "-unbound"
			w = h.request(tc.path, body, relayTestToken)
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, []string{"ch-0.invalid", "ch-1.invalid", "ch-1.invalid"}, calls)
		})
	}
}

func TestLargeResponsesPreludeFailoverSwitchesChannels(t *testing.T) {
	for _, tc := range []struct {
		path     string
		body     string
		expected string
	}{
		{
			path:     "/v1/responses",
			body:     `{"model":"gpt-4o","stream":true,"input":"hello"}`,
			expected: "event: response.completed",
		},
		{
			path:     "/v1/chat/completions",
			body:     `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hello"}]}`,
			expected: "data: [DONE]",
		},
		{
			path:     "/v1/messages",
			body:     `{"model":"gpt-4o","stream":true,"max_tokens":50,"messages":[{"role":"user","content":"hello"}]}`,
			expected: "event: message_stop",
		},
	} {
		t.Run(tc.path, func(t *testing.T) {
			h := newResponsesTestGateway(t, 2)
			var calls []string
			h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.URL.Host)
				w.Header().Set("Content-Type", "text/event-stream")
				if r.URL.Host == "ch-0.invalid" {
					io.WriteString(w, largeResponsesPrelude("failed-id")+capacityFrame)
					return
				}
				io.WriteString(w, responsesAnswer(h.session))
			})

			w := h.request(tc.path, tc.body, relayTestToken)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, []string{"ch-0.invalid", "ch-1.invalid"}, calls)
			assert.NotContains(t, w.Body.String(), "failed-id")
			assert.NotContains(t, w.Body.String(), "overloaded")
			assert.Contains(t, w.Body.String(), tc.expected)
		})
	}
}

func TestResponsesOverloadBudgetAndCooldownFallback(t *testing.T) {
	h := newResponsesTestGateway(t, 3)
	common.MemoryCacheEnabled = false
	var calls []string
	h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Host)
		if r.URL.Host == "ch-0.invalid" {
			w.WriteHeader(529)
		} else if r.URL.Host == "ch-1.invalid" {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"code":"rate_limit_exceeded","message":"too many concurrent requests"}}`)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, "<html>private upstream diagnostics</html>")
		}
	})
	const body = `{"model":"gpt-4o","input":"hi","stream":true}`
	w := h.request("/v1/responses", body, relayTestToken)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Equal(t, []string{"ch-0.invalid", "ch-1.invalid", "ch-2.invalid"}, calls)
	assert.NotContains(t, w.Body.String(), "private upstream diagnostics")
	assert.Equal(t, "pre_output_overload", gjson.GetBytes(w.Body.Bytes(), "error.code").String())
	h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Host)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, responsesAnswer(h.session))
	})
	w = h.request("/v1/responses", body, relayTestToken)
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Len(t, calls, 4)
}

type cancelResponsesWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w *cancelResponsesWriter) Flush() {
	w.ResponseRecorder.Flush()
	if strings.Contains(w.Body.String(), "event: response.completed") || gjson.GetBytes(w.Body.Bytes(), "status").String() == "completed" {
		w.cancel()
	}
}

func TestResponsesContinuationOwnership(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			h := newResponsesTestGateway(t, 2)
			user := model.User{Username: "other-responses-user", AffCode: "other", Status: common.UserStatusEnabled, Group: "default", Quota: 100_000}
			require.NoError(t, model.DB.Create(&user).Error)
			token := model.Token{UserId: user.Id, Key: "otherresponsestoken", Status: common.TokenStatusEnabled, Group: "default", ExpiredTime: -1, RemainQuota: 100_000}
			require.NoError(t, model.DB.Create(&token).Error)
			var calls []string
			h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.URL.Host)
				if len(calls) > 1 {
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, responsesPrelude("discard")+capacityFrame)
					return
				}
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, responsesAnswer(h.session))
				} else {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprintf(w, answerObject, h.session)
				}
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			body := fmt.Sprintf(`{"model":"gpt-4o","input":"hi","stream":%t}`, stream)
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/responses", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+relayTestToken)
			w := &cancelResponsesWriter{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
			h.engine.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.ErrorIs(t, ctx.Err(), context.Canceled)
			previous := h.session
			// Reverse the channel order. Only the response binding can select ch-0.
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", h.ids[1]).Update("priority", 100).Error)
			require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", h.ids[1]).Update("priority", 100).Error)
			model.InitChannelCache()
			body = fmt.Sprintf(`{"model":"gpt-4o","input":"next","previous_response_id":%q,"stream":true}`, previous)
			r := h.request("/v1/responses", body, token.Key)
			require.Equal(t, http.StatusNotFound, r.Code, r.Body.String())
			require.Len(t, calls, 1)
			r = h.request("/responses/compact", body, token.Key)
			require.Equal(t, http.StatusNotFound, r.Code, r.Body.String())
			assert.Contains(t, r.Body.String(), "Response not found")
			require.Len(t, calls, 1)
			ambiguous := strings.Replace(body, `"previous_response_id":`, `"previous_response_id":"missing","previous_response_id":`, 1)
			ambiguousRequest := httptest.NewRequest(http.MethodPost, "/responses", strings.NewReader(ambiguous))
			ambiguousRequest.Header.Set("Accept-Language", "zh-CN")
			ambiguousRequest.Header.Set("Authorization", "Bearer "+token.Key)
			ambiguousRequest.Header.Set("Content-Type", "application/json")
			r = httptest.NewRecorder()
			h.engine.ServeHTTP(r, ambiguousRequest)
			require.Equal(t, http.StatusBadRequest, r.Code, r.Body.String())
			assert.Contains(t, r.Body.String(), "previous_response_id 只能提供一次")
			require.Len(t, calls, 1)
			r = h.request("/v1/responses", body, relayTestToken)
			assert.Equal(t, http.StatusServiceUnavailable, r.Code, r.Body.String())
			assert.Equal(t, []string{"ch-0.invalid", "ch-0.invalid"}, calls)
			// A cache miss still permits a request but never an overload switch.
			r = h.request("/responses", strings.Replace(body, previous, "unknown-response", 1), relayTestToken)
			assert.Equal(t, http.StatusServiceUnavailable, r.Code, r.Body.String())
			assert.Equal(t, []string{"ch-0.invalid", "ch-0.invalid", "ch-1.invalid"}, calls)
		})
	}
}

func TestResponsesIncompleteContinuationPinsUpstreamCredential(t *testing.T) {
	for _, kind := range []string{"response.incomplete", "response.done"} {
		t.Run(kind, func(t *testing.T) {
			h := newResponsesTestGateway(t, 1)
			var ch model.Channel
			require.NoError(t, model.DB.First(&ch, h.ids[0]).Error)
			ch.ChannelInfo.IsMultiKey = true
			ch.ChannelInfo.MultiKeySize = 2
			ch.Key = "first-key\nsecond-key"
			require.NoError(t, model.DB.Save(&ch).Error)
			model.InitChannelCache()
			var keys []string
			h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
				keys = append(keys, r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, `data: {"type":%q,"response":{"status":"incomplete","id":%q}}`+"\n\n", kind, h.session)
			})
			body := `{"model":"gpt-4o","input":"next","stream":true}`
			w := h.request("/responses", body, relayTestToken)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, []string{"Bearer first-key"}, keys)
			ch.Key = "second-key\nfirst-key"
			require.NoError(t, model.DB.Save(&ch).Error)
			model.InitChannelCache()
			next := fmt.Sprintf(`{"model":"gpt-4o","input":"next","stream":true,"previous_response_id":%q}`, h.session)
			w = h.request("/responses", next, relayTestToken)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, []string{"Bearer first-key", "Bearer first-key"}, keys)
			ch.Key = "second-key"
			require.NoError(t, model.DB.Save(&ch).Error)
			model.InitChannelCache()
			w = h.request("/responses", next, relayTestToken)
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Len(t, keys, 2)
		})
	}
}

func TestResponsesPreludeCommitBoundary(t *testing.T) {
	const failure = "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"temporarily overloaded\"}}}\n\n"
	for _, tc := range []struct {
		name, path, prefix string
		stream, retry      bool
	}{
		{"exactly 1 MiB", "/responses", ":" + strings.Repeat("x", (1<<20)-3) + "\n\n", true, true},
		{"over 1 MiB", "/responses", ":" + strings.Repeat("x", (1<<20)+1-3) + "\n\n", true, false},
		{"semantic output", "/responses", "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n", true, false},
		{"buffered semantic output", "/messages", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newResponsesTestGateway(t, 2)
			common.RetryTimes = 4
			var calls []string
			h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				calls = append(calls, r.URL.Host)
				if len(calls) == 1 {
					io.WriteString(w, tc.prefix+failure)
				} else {
					io.WriteString(w, responsesAnswer(h.session))
				}
			})
			body := fmt.Sprintf(`{"model":"gpt-4o","input":"hi","messages":[{"role":"user","content":"hi"}],"max_tokens":50,"stream":%t}`, tc.stream)
			w := h.request(tc.path, body, relayTestToken)
			if tc.retry {
				assert.Equal(t, []string{"ch-0.invalid", "ch-1.invalid"}, calls)
				assert.Equal(t, responsesAnswer(h.session), w.Body.String())
				return
			}
			assert.Equal(t, []string{"ch-0.invalid"}, calls)
			if tc.stream {
				assert.Equal(t, http.StatusOK, w.Code)
				assert.True(t, strings.HasPrefix(w.Body.String(), tc.prefix))
				assert.Contains(t, w.Body.String(), "temporarily overloaded")
			} else {
				assert.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
				assert.True(t, gjson.ValidBytes(w.Body.Bytes()))
			}
		})
	}
}

func TestResponsesFailedSwitchesPreserveAffinity(t *testing.T) {
	h := newResponsesTestGateway(t, 6)
	common.RetryTimes = 5
	// Put this session on the lowest-priority channel before recovery starts.
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader("{}"))
	c.Request.Header.Set("X-Session-Id", h.session)
	_, found := service.GetPreferredChannelByAffinity(c, "gpt-4o", "default")
	require.False(t, found)
	service.RecordChannelAffinity(c, h.ids[5])
	var calls []string
	h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Host)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, responsesPrelude("discard")+capacityFrame)
	})
	w := h.request("/responses", `{"model":"gpt-4o","input":"hi","stream":true}`, relayTestToken)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, []string{"ch-5.invalid", "ch-0.invalid", "ch-1.invalid", "ch-2.invalid", "ch-3.invalid"}, calls)
	id, found := service.GetPreferredChannelByAffinity(c, "gpt-4o", "default")
	require.True(t, found)
	assert.Equal(t, h.ids[5], id)
	var consumes int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&consumes).Error)
	assert.Zero(t, consumes)
}

type responsesTransport func(*http.Request) (*http.Response, error)

func (rt responsesTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestResponsesPreludeKeepalive(t *testing.T) {
	h := newResponsesTestGateway(t, 1)
	settings := operation_setting.GetGeneralSetting()
	enabled, interval := settings.PingIntervalEnabled, settings.PingIntervalSeconds
	settings.PingIntervalEnabled, settings.PingIntervalSeconds = true, 1
	t.Cleanup(func() { settings.PingIntervalEnabled, settings.PingIntervalSeconds = enabled, interval })
	// Hold both phases for a full configured heartbeat interval. A ping in
	// either phase changes the observed HTTP status and contaminates the body.
	h.client.Transport = responsesTransport(func(r *http.Request) (*http.Response, error) {
		time.Sleep(1100 * time.Millisecond)
		reader, writer := io.Pipe()
		go func() {
			defer writer.Close()
			if _, err := io.WriteString(writer, responsesPrelude("must-not-leak")); err != nil {
				return
			}
			time.Sleep(1100 * time.Millisecond)
			io.WriteString(writer, capacityFrame)
		}()
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader, Request: r}, nil
	})
	w := h.request("/messages", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"max_tokens":16,"stream":true}`, relayTestToken)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.True(t, gjson.ValidBytes(w.Body.Bytes()))
	assert.NotContains(t, w.Body.String(), ": PING")
	assert.NotContains(t, w.Body.String(), "must-not-leak")
}

func TestResponsesBindingDetachedWriteKeepsOwner(t *testing.T) {
	newResponsesTestGateway(t, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/responses", nil)
	id := fmt.Sprintf("response-detached-%d", responsesTestChannelID.Add(1))
	c.Set("id", 17)
	c.Set("channel_id", 23)
	c.Set("token_id", 31)
	require.Nil(t, service.RecordResponsesBinding(c, id))
	c.Set("channel_id", 25)
	c.Set("token_id", 32)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "rotated")
	require.Nil(t, service.RecordResponsesBinding(c, id))
	var stored model.ResponseBinding
	require.NoError(t, model.DB.Where("user_id = ?", 17).Take(&stored).Error)
	assert.Equal(t, 25, stored.ChannelID)
	assert.Equal(t, 32, stored.TokenID)
	assert.Equal(t, model.ResponseKeyFingerprint("rotated"), stored.KeyFingerprint)
	c.Set("id", 18)
	c.Set("channel_id", 24)
	require.NotNil(t, service.RecordResponsesBinding(c, id))
	rejection := service.ResolveResponsesBinding(c, id)
	require.NotNil(t, rejection)
	assert.Equal(t, http.StatusNotFound, rejection.StatusCode)
	c.Set("id", 17)
	require.Nil(t, service.ResolveResponsesBinding(c, id))
	assert.Equal(t, 25, common.GetContextKeyInt(c, constant.ContextKeyResponsesBoundChannel))
	assert.Equal(t, stored.KeyFingerprint, common.GetContextKeyString(c, constant.ContextKeyResponsesBoundKey))
}

func TestResponsesBindingRecoversAfterMissingTable(t *testing.T) {
	setupRelayRouterTestDB(t)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/responses", nil)
	c.Set("id", 17)
	c.Set("channel_id", 23)
	id := fmt.Sprintf("response-missing-table-%d", responsesTestChannelID.Add(1))
	require.Nil(t, service.RecordResponsesBinding(c, id))
	collision := id + "-collision"
	require.Nil(t, service.RecordResponsesBinding(c, collision))

	require.NoError(t, model.DB.AutoMigrate(&model.ResponseBinding{}))
	// A pending cache entry cannot displace a different durable owner on recovery.
	require.NoError(t, model.DB.Create(&model.ResponseBinding{
		ResponseID: fmt.Sprintf("%x", sha256.Sum256([]byte(collision))), UserID: 18, ChannelID: 24,
	}).Error)
	conflict := service.ResolveResponsesBinding(c, collision)
	require.NotNil(t, conflict)
	assert.Equal(t, http.StatusNotFound, conflict.StatusCode)

	require.Nil(t, service.ResolveResponsesBinding(c, id))
	assert.Equal(t, 23, common.GetContextKeyInt(c, constant.ContextKeyResponsesBoundChannel))
	c.Set("id", 18)
	rejection := service.ResolveResponsesBinding(c, id)
	require.NotNil(t, rejection)
	assert.Equal(t, http.StatusNotFound, rejection.StatusCode)
}

func TestPassThroughServiceTierWireBody(t *testing.T) {
	h := newResponsesTestGateway(t, 1)
	received := make(chan string, 1)
	h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if !assert.NoError(t, err) {
			return
		}
		received <- string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, answerObject, "resp_tier")
	})
	channel := model.Channel{Id: h.ids[0]}
	channel.SetSetting(dto.ChannelSettings{PassThroughBodyEnabled: true})
	for _, allow := range []bool{false, true} {
		channel.SetOtherSettings(dto.ChannelOtherSettings{AllowServiceTier: allow})
		require.NoError(t, model.DB.Model(&channel).Updates(map[string]any{"type": constant.ChannelTypeOpenAI, "settings": channel.OtherSettings, "setting": channel.Setting}).Error)
		model.InitChannelCache()
		for _, path := range []string{"/v1/responses", "/v1/responses/compact"} {
			const rest = `"model": "gpt-4o","input":"hi","extension":{"service_tier":"keep","amount":1.00}`
			for _, tier := range []string{`"service_tier":"priority",`, `"service_tier":null,"service_tier":"priority",`, ""} {
				raw := "{" + tier + rest + "}"
				w := h.request(path, raw, relayTestToken)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				want := "{" + rest + "}"
				if allow {
					want = raw
				}
				require.Len(t, received, 1)
				assert.Equal(t, want, <-received, "%s allow=%v", path, allow)
			}
		}
	}
}

func TestAlphaSearchStripsServiceTier(t *testing.T) {
	h := newResponsesTestGateway(t, 1)
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", h.ids[0]).Update("type", constant.ChannelTypeNewAPI).Error)
	model.InitChannelCache()
	var wire []byte
	h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		var err error
		wire, err = io.ReadAll(r.Body)
		require.NoError(t, err)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"results":[]}`)
	})
	w := h.request("/v1/alpha/search", `{"model":"gpt-4o","query":"weather","service_tier":"priority"}`, relayTestToken)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"model":"gpt-4o","query":"weather"}`, string(wire))
}

func TestAccountCapacityUnavailableCooldownAndFailover(t *testing.T) {
	h := newResponsesTestGateway(t, 2)
	common.RetryTimes = 2
	// Ensure 503 is retryable in global retry settings (matches production).
	prevRetry := operation_setting.AutomaticRetryStatusCodeRanges
	require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString("429,500-599"))
	t.Cleanup(func() { operation_setting.AutomaticRetryStatusCodeRanges = prevRetry })

	var hosts []string
	h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		hosts = append(hosts, r.URL.Host)
		if r.URL.Host == "ch-0.invalid" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "240")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"message":"No eligible account currently has capacity for this request.","type":"openai_error","code":"account_capacity_unavailable"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, responsesAnswer("resp_ok"))
	})

	// First request hits ch-0 -> 503 account_capacity_unavailable -> skips ch-0 and fails over to ch-1.
	w1 := h.request("/v1/responses", `{"model":"gpt-4o","input":"hi","stream":true}`, relayTestToken)
	require.Equal(t, http.StatusOK, w1.Code, w1.Body.String())
	assert.Equal(t, []string{"ch-0.invalid", "ch-1.invalid"}, hosts)
	assert.True(t, service.IsChannelCoolingDown(h.ids[0]))

	// Subsequent request skips cooled-down ch-0 on the first attempt and goes directly to ch-1.
	hosts = nil
	w2 := h.request("/v1/responses", `{"model":"gpt-4o","input":"hi again","stream":true}`, relayTestToken)
	require.Equal(t, http.StatusOK, w2.Code, w2.Body.String())
	assert.Equal(t, []string{"ch-1.invalid"}, hosts)
}

func TestSingleChannel429DoesNotRepeatAndPreserves429(t *testing.T) {
	h := newResponsesTestGateway(t, 1)
	common.RetryTimes = 2
	prevRetry := operation_setting.AutomaticRetryStatusCodeRanges
	require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString("429,500-599"))
	t.Cleanup(func() { operation_setting.AutomaticRetryStatusCodeRanges = prevRetry })

	var attempts int
	h.client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"Resource has been exhausted (e.g. check quota).","type":"rate_limit_error","code":"resource_exhausted"}}`)
	})

	w := h.request("/v1/responses", `{"model":"gpt-4o","input":"hi","stream":false}`, relayTestToken)
	assert.Equal(t, 1, attempts, "sole rate-limited channel must not be hammered repeatedly on 429")
	assert.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "Resource has been exhausted")
}
