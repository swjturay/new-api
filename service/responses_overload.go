package service

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
)

const (
	ErrorCodePreOutputOverload          types.ErrorCode = "pre_output_overload"
	ErrorCodeConcurrencyQueueTimeout    types.ErrorCode = "concurrency_queue_timeout"
	ErrorCodeAccountCapacityUnavailable types.ErrorCode = "account_capacity_unavailable"
	ErrorCodeInvalidEncryptedContent    types.ErrorCode = "invalid_encrypted_content"
	MaxPreOutputSwitches                                = 4
	DefaultOverloadCooldown                             = 20 * time.Second
	DefaultCapacityCooldown                             = 15 * time.Second
	MinCapacityCooldown                                 = 15 * time.Second
	MaxCapacityCooldown                                 = 60 * time.Second
)

// Cooldown is advisory and local to this gateway. Attempt exclusion is strict
// and request-scoped, even if the cooldown expires during the request.
var channelCooldowns = hot.NewHotCache[int, time.Time](hot.LRU, 100_000).WithTTL(MaxCapacityCooldown).WithJanitor().Build()

func SetChannelCooldown(channelID int, duration time.Duration) {
	if channelID <= 0 || duration <= 0 {
		return
	}
	if duration > MaxCapacityCooldown {
		duration = MaxCapacityCooldown
	}
	channelCooldowns.Set(channelID, time.Now().Add(duration))
}

func IsChannelCoolingDown(channelID int) bool {
	if channelID <= 0 {
		return false
	}
	expiresAt, found, _ := channelCooldowns.Get(channelID)
	if !found {
		return false
	}
	if !time.Now().Before(expiresAt) {
		channelCooldowns.Delete(channelID)
		return false
	}
	return true
}

func CoolingDownChannelIDs() []int {
	now := time.Now()
	keys := channelCooldowns.Keys()
	active := make([]int, 0, len(keys))
	for _, id := range keys {
		expiresAt, found, _ := channelCooldowns.Get(id)
		if !found {
			continue
		}
		if now.Before(expiresAt) {
			active = append(active, id)
		} else {
			channelCooldowns.Delete(id)
		}
	}
	return active
}

func IsAccountCapacityUnavailable(err *types.NewAPIError) bool {
	if err == nil || err.StatusCode != http.StatusServiceUnavailable {
		return false
	}
	if strings.EqualFold(string(err.GetErrorCode()), string(ErrorCodeAccountCapacityUnavailable)) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no eligible account") || strings.Contains(msg, "account_capacity_unavailable")
}

func OverloadCooldownDuration(retryAfter time.Duration) time.Duration {
	if retryAfter <= 0 {
		return DefaultOverloadCooldown
	}
	if retryAfter < DefaultOverloadCooldown {
		return DefaultOverloadCooldown
	}
	if retryAfter > MaxCapacityCooldown {
		return MaxCapacityCooldown
	}
	return retryAfter
}

func CapacityCooldownDuration(err *types.NewAPIError) time.Duration {
	if err == nil || err.RetryAfter <= 0 {
		return DefaultCapacityCooldown
	}
	if err.RetryAfter < MinCapacityCooldown {
		return MinCapacityCooldown
	}
	if err.RetryAfter > MaxCapacityCooldown {
		return MaxCapacityCooldown
	}
	return err.RetryAfter
}

func ShouldTransientCooldown(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	return err.GetErrorCode() == ErrorCodePreOutputOverload || IsAccountCapacityUnavailable(err)
}

func ChannelSkipsOverloadCooldown(c *gin.Context, relayInfo *relaycommon.RelayInfo) bool {
	if relayInfo != nil && relayInfo.ChannelSetting.SkipOverloadCooldown {
		return true
	}
	if c != nil {
		if setting, ok := common.GetContextKeyType[relaykitdto.ChannelSettings](c, constant.ContextKeyChannelSetting); ok && setting.SkipOverloadCooldown {
			return true
		}
	}
	return false
}

func IsPreOutputSwitchError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	code := err.GetErrorCode()
	return code == ErrorCodePreOutputOverload || code == ErrorCodeConcurrencyQueueTimeout
}

func IsConcurrencyQueueTimeout(upstream types.OpenAIError) bool {
	code, _ := upstream.Code.(string)
	for _, kind := range []string{code, upstream.Type} {
		if strings.EqualFold(strings.TrimSpace(kind), "concurrency_queue_timeout") {
			return true
		}
	}
	message := strings.ToLower(upstream.Message)
	return strings.Contains(message, "concurrency_queue_timeout") ||
		strings.Contains(message, "waiting for available concurrency")
}

func IsUpstreamOverload(upstream types.OpenAIError, status int) bool {
	if IsConcurrencyQueueTimeout(upstream) {
		return false
	}
	code, _ := upstream.Code.(string)
	for _, kind := range []string{code, upstream.Type} {
		switch strings.ToLower(kind) {
		case "server_is_overloaded", "slow_down", "overloaded_error", "service_unavailable_error", "account_capacity_unavailable":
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

func PreOutputQueueTimeout(message string) *types.NewAPIError {
	if message == "" {
		message = "Timed out waiting for available concurrency in the gateway."
	}
	return types.NewOpenAIError(errors.New(message), ErrorCodeConcurrencyQueueTimeout, http.StatusServiceUnavailable)
}

func PreOutputOverload(c *gin.Context, message string) *types.NewAPIError {
	if message == "" {
		message = i18n.T(c, i18n.MsgRelayUpstreamOverloaded)
	}
	return types.NewOpenAIError(errors.New(message), ErrorCodePreOutputOverload, http.StatusServiceUnavailable)
}

func IsInvalidEncryptedContent(upstream types.OpenAIError) bool {
	code, _ := upstream.Code.(string)
	if strings.EqualFold(strings.TrimSpace(code), string(ErrorCodeInvalidEncryptedContent)) {
		return true
	}
	msg := strings.ToLower(upstream.Message)
	return strings.Contains(msg, "encrypted content") &&
		(strings.Contains(msg, "could not be verified") ||
			strings.Contains(msg, "invalid_encrypted_content") ||
			strings.Contains(msg, "reasoning hydration failed"))
}

func IsInvalidEncryptedContentError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(string(err.GetErrorCode())), string(ErrorCodeInvalidEncryptedContent)) {
		return true
	}
	if upstream, ok := err.RelayError.(types.OpenAIError); ok && IsInvalidEncryptedContent(upstream) {
		return true
	}
	return false
}

func PreOutputInvalidEncryptedContent(upstream types.OpenAIError) *types.NewAPIError {
	if strings.TrimSpace(upstream.Type) == "" {
		upstream.Type = "invalid_request_error"
	}
	if upstream.Code == nil || strings.TrimSpace(fmt.Sprint(upstream.Code)) == "" {
		upstream.Code = string(ErrorCodeInvalidEncryptedContent)
	}
	if strings.TrimSpace(upstream.Message) == "" {
		upstream.Message = "The encrypted content could not be verified."
	}
	return types.WithOpenAIError(upstream, http.StatusBadRequest)
}
