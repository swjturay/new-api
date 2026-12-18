package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCapacityCooldownAndRetryAfterParsing(t *testing.T) {
	t.Run("parses Retry-After seconds and clamps to 15s-60s", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			header     string
			headerVal  string
			wantHeader time.Duration
			wantClamp  time.Duration
		}{
			{"empty defaults to 15s", "", "", 0, DefaultCapacityCooldown},
			{"5s clamps up to 15s", "Retry-After", "5", 5 * time.Second, MinCapacityCooldown},
			{"35s kept as 35s", "Retry-After", "35", 35 * time.Second, 35 * time.Second},
			{"315s clamps down to 60s", "Retry-After", "315", 315 * time.Second, MaxCapacityCooldown},
			{"ms header 42000ms kept as 42s", "Retry-After-Ms", "42000", 42 * time.Second, 42 * time.Second},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resp := &http.Response{
					StatusCode: http.StatusServiceUnavailable,
					Header:     make(http.Header),
					Body: io.NopCloser(strings.NewReader(
						`{"error":{"message":"No eligible account currently has capacity for this request.","type":"openai_error","code":"account_capacity_unavailable"}}`,
					)),
				}
				if tc.header != "" {
					resp.Header.Set(tc.header, tc.headerVal)
				}
				apiErr := RelayErrorHandler(context.Background(), resp, false)
				require.NotNil(t, apiErr)
				assert.Equal(t, tc.wantHeader, apiErr.RetryAfter)
				assert.True(t, IsAccountCapacityUnavailable(apiErr))
				assert.True(t, ShouldTransientCooldown(apiErr))
				assert.Equal(t, tc.wantClamp, CapacityCooldownDuration(apiErr))
			})
		}
	})

	t.Run("per-channel cooldown honors expiration", func(t *testing.T) {
		const chID = 998877
		channelCooldowns.Delete(chID)
		assert.False(t, IsChannelCoolingDown(chID))

		SetChannelCooldown(chID, 25*time.Millisecond)
		assert.True(t, IsChannelCoolingDown(chID))
		assert.Contains(t, CoolingDownChannelIDs(), chID)

		time.Sleep(40 * time.Millisecond)
		assert.False(t, IsChannelCoolingDown(chID))
		assert.NotContains(t, CoolingDownChannelIDs(), chID)
	})

	t.Run("non-503 error is not treated as capacity unavailable", func(t *testing.T) {
		err429 := types.NewOpenAIError(errors.New("No eligible account"), ErrorCodeAccountCapacityUnavailable, http.StatusTooManyRequests)
		assert.False(t, IsAccountCapacityUnavailable(err429))
		assert.False(t, ShouldTransientCooldown(err429))
	})

	t.Run("OverloadCooldownDuration and IsUpstreamOverload", func(t *testing.T) {
		assert.Equal(t, DefaultOverloadCooldown, OverloadCooldownDuration(0))
		assert.Equal(t, DefaultOverloadCooldown, OverloadCooldownDuration(5*time.Second))
		assert.Equal(t, 45*time.Second, OverloadCooldownDuration(45*time.Second))
		assert.Equal(t, MaxCapacityCooldown, OverloadCooldownDuration(357*time.Second))

		assert.Equal(t, 357*time.Second, ParseRetryAfterValues("357", ""))
		assert.Equal(t, 357*time.Second, ParseRetryAfterValues("357", "357000"))

		assert.True(t, IsUpstreamOverload(types.OpenAIError{Code: "server_is_overloaded", Type: "service_unavailable_error"}, 0))
		assert.True(t, IsUpstreamOverload(types.OpenAIError{Code: "account_capacity_unavailable", Type: "openai_error"}, 0))
		assert.True(t, IsConcurrencyQueueTimeout(types.OpenAIError{Code: "concurrency_queue_timeout"}))
		assert.True(t, IsConcurrencyQueueTimeout(types.OpenAIError{Message: "Timed out waiting for available concurrency in the gateway."}))
		assert.False(t, IsUpstreamOverload(types.OpenAIError{Code: "concurrency_queue_timeout"}, 0))
		assert.False(t, IsUpstreamOverload(types.OpenAIError{Code: "concurrency_queue_timeout"}, http.StatusServiceUnavailable))
		assert.False(t, IsUpstreamOverload(types.OpenAIError{Message: "Timed out waiting for available concurrency in the gateway."}, 0))
		assert.False(t, IsUpstreamOverload(types.OpenAIError{Code: "context_length_exceeded", Message: "context too long"}, 400))
	})
}

func TestSkipOverloadCooldownSetting(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("skip_overload_cooldown suppresses global cooldown on pre_output_overload", func(t *testing.T) {
		const chID = 998881
		channelCooldowns.Delete(chID)
		t.Cleanup(func() { channelCooldowns.Delete(chID) })

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelSetting, relaykitdto.ChannelSettings{SkipOverloadCooldown: true})

		err := PreOutputOverload(c, "Our servers are currently overloaded.")
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelSetting: relaykitdto.ChannelSettings{SkipOverloadCooldown: true}}}
		ProcessChannelError(c, types.ChannelError{ChannelId: chID}, err, info)
		assert.False(t, IsChannelCoolingDown(chID), "skip_overload_cooldown must not cool down the channel globally")

		RecordPolicyFailure(c, chID, err, PolicyDecision{Action: "retry", Reason: "pre_output_overload", Source: "routing"})
		events := RequestPolicy(c).Events()
		require.NotEmpty(t, events)
		assert.Equal(t, "unchanged", events[len(events)-1].Health)
	})

	t.Run("default channel still sets global cooldown on pre_output_overload", func(t *testing.T) {
		const chID = 998882
		channelCooldowns.Delete(chID)
		t.Cleanup(func() { channelCooldowns.Delete(chID) })

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		err := PreOutputOverload(c, "Our servers are currently overloaded.")
		ProcessChannelError(c, types.ChannelError{ChannelId: chID}, err, nil)
		assert.True(t, IsChannelCoolingDown(chID))

		RecordPolicyFailure(c, chID, err, PolicyDecision{Action: "retry", Reason: "pre_output_overload", Source: "routing"})
		events := RequestPolicy(c).Events()
		require.NotEmpty(t, events)
		assert.Equal(t, "transient_cooldown", events[len(events)-1].Health)
	})

	t.Run("skip_overload_cooldown still cools down on account_capacity_unavailable", func(t *testing.T) {
		const chID = 998883
		channelCooldowns.Delete(chID)
		t.Cleanup(func() { channelCooldowns.Delete(chID) })

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelSetting, relaykitdto.ChannelSettings{SkipOverloadCooldown: true})
		err := types.NewOpenAIError(errors.New("No eligible account"), ErrorCodeAccountCapacityUnavailable, http.StatusServiceUnavailable)
		ProcessChannelError(c, types.ChannelError{ChannelId: chID}, err, nil)
		assert.True(t, IsChannelCoolingDown(chID), "account_capacity_unavailable must still trigger cooldown")
	})
}

func TestConcurrencyQueueTimeoutSkipsCooldownAndSessionBreaker(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const chID = 998884
	channelCooldowns.Delete(chID)
	t.Cleanup(func() { channelCooldowns.Delete(chID) })

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c, constant.ContextKeyOpenAISessionSeed, "seed-queue-timeout")

	err := PreOutputQueueTimeout("")
	assert.Equal(t, ErrorCodeConcurrencyQueueTimeout, err.GetErrorCode())
	assert.Equal(t, http.StatusServiceUnavailable, err.StatusCode)
	assert.True(t, IsPreOutputSwitchError(err))
	assert.False(t, ShouldTransientCooldown(err))
	assert.False(t, ShouldDisableChannel(err))
	assert.False(t, IsSessionOverloadError(err))
	assert.False(t, IsUpstreamSessionOverload(types.OpenAIError{Code: "concurrency_queue_timeout", Type: "service_unavailable_error"}, http.StatusServiceUnavailable))

	decision := DecideRelayRetry(c, err, 0)
	assert.Equal(t, "retry", decision.Action)
	assert.Equal(t, string(ErrorCodeConcurrencyQueueTimeout), decision.Reason)

	ProcessChannelError(c, types.ChannelError{ChannelId: chID, AutoBan: true}, err, nil)
	assert.False(t, IsChannelCoolingDown(chID), "concurrency_queue_timeout must not cool down the channel")

	RecordPolicyFailure(c, chID, err, decision)
	events := RequestPolicy(c).Events()
	require.NotEmpty(t, events)
	assert.Equal(t, "unchanged", events[len(events)-1].Health)
}

func TestInvalidEncryptedContentDetectionAndRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := types.OpenAIError{
		Type:    "invalid_request_error",
		Code:    "invalid_encrypted_content",
		Message: "The encrypted content for item rs_00e630d480f8a4dd016b1f9487772baea9d9a7891a2d80d7e0 could not be verified. Reason: reasoning hydration failed: Encrypted content item_id did not match the target item id.",
	}
	assert.True(t, IsInvalidEncryptedContent(upstream))
	assert.True(t, IsInvalidEncryptedContent(types.OpenAIError{Message: "The encrypted content for item rs_123 could not be verified."}))
	assert.False(t, IsInvalidEncryptedContent(types.OpenAIError{Code: "context_length_exceeded", Message: "context too long"}))

	apiErr := PreOutputInvalidEncryptedContent(upstream)
	assert.True(t, IsInvalidEncryptedContentError(apiErr))
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	assert.False(t, ShouldTransientCooldown(apiErr))
	assert.False(t, ShouldDisableChannel(apiErr))

	// 1st attempt: triggers strip_invalid_encrypted_content retry on the same channel.
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	assert.Equal(t, PolicyDecision{Action: "retry", Reason: "strip_invalid_encrypted_content", Source: "routing"}, DecideRelayRetry(c, apiErr, 0))

	// 2nd attempt (after stripping): allows 1 alternate-channel fallback.
	common.SetContextKey(c, constant.ContextKeyStripEncryptedContent, true)
	assert.Equal(t, PolicyDecision{Action: "retry", Reason: "encrypted_content_fallback", Source: "routing"}, DecideRelayRetry(c, apiErr, 0))

	// 3rd attempt (after fallback): stops cleanly.
	common.SetContextKey(c, constant.ContextKeyEncryptedContentFallback, true)
	assert.Equal(t, PolicyDecision{Action: "stop", Reason: "invalid_encrypted_content_exhausted", Source: "routing"}, DecideRelayRetry(c, apiErr, 0))

	// Guard: stateful continuation (previous_response_id) must not retry.
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	common.SetContextKey(c2, constant.ContextKeyPreviousResponseID, "resp_123")
	assert.Equal(t, PolicyDecision{Action: "stop", Reason: "responses_continuation", Source: "routing"}, DecideRelayRetry(c2, apiErr, 1))
}
