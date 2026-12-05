package service

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
)

const ErrorCodePreOutputOverload types.ErrorCode = "pre_output_overload"
const MaxPreOutputSwitches = 4

// Cooldown is advisory and local to this gateway. Attempt exclusion is strict
// and request-scoped, even if the cooldown expires during the request.
var channelCooldowns = hot.NewHotCache[int, bool](hot.LRU, 100_000).WithTTL(20 * time.Second).WithJanitor().Build()

func IsUpstreamOverload(upstream types.OpenAIError, status int) bool {
	code, _ := upstream.Code.(string)
	for _, kind := range []string{code, upstream.Type} {
		switch strings.ToLower(kind) {
		case "server_is_overloaded", "slow_down", "overloaded_error", "service_unavailable_error":
			return true
		case "quota_exhausted", "usage_limit_reached", "insufficient_quota", "context_length_exceeded", "invalid_request_error":
			return false
		}
	}
	if status == http.StatusServiceUnavailable || status == 529 {
		return true
	}
	message := strings.ToLower(upstream.Message)
	return strings.Contains(message, "overloaded") || strings.Contains(message, "too many concurrent") ||
		strings.Contains(message, "concurrency limit") || (strings.Contains(message, "try again later") &&
		(strings.Contains(message, "server") || strings.Contains(message, "capacity")))
}

func PreOutputOverload(c *gin.Context, message string) *types.NewAPIError {
	if message == "" {
		message = i18n.T(c, i18n.MsgRelayUpstreamOverloaded)
	}
	return types.NewOpenAIError(errors.New(message), ErrorCodePreOutputOverload, http.StatusServiceUnavailable)
}
