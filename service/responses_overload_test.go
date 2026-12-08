package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/relaykit/types"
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
		assert.False(t, IsUpstreamOverload(types.OpenAIError{Code: "context_length_exceeded", Type: "invalid_request_error"}, 400))
	})
}
