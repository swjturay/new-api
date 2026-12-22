package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

// DecideRelayRetry is the single retry decision for relay attempts. The reason
// is recorded in the request policy decision events of the log details.
func DecideRelayRetry(c *gin.Context, err *types.NewAPIError, retryTimes int) PolicyDecision {
	if err == nil {
		return PolicyDecision{Action: "stop", Reason: "request_completed", Source: "system"}
	}
	if IsPreOutputSwitchError(err) {
		if c.Writer.Written() || c.Request.Context().Err() != nil {
			return PolicyDecision{Action: "stop", Reason: "response_started_or_client_gone", Source: "system"}
		}
		if common.GetContextKeyString(c, constant.ContextKeyPreviousResponseID) != "" || common.GetContextKeyInt(c, constant.ContextKeyResponsesBoundChannel) != 0 {
			return PolicyDecision{Action: "stop", Reason: "responses_continuation", Source: "routing"}
		}
		if common.GetContextKeyInt(c, constant.ContextKeyPreOutputSwitches) >= MaxPreOutputSwitches {
			return PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "routing"}
		}
		if _, pinned, _ := GetChannelConstraints(c).ResolvedPin(); pinned {
			return PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}
		}
		if !ShouldSkipRetryAfterChannelAffinityFailure(c) {
			return PolicyDecision{Action: "retry", Reason: string(err.GetErrorCode()), Source: "routing"}
		}
	}
	if IsInvalidEncryptedContentError(err) {
		if c.Writer.Written() || c.Request.Context().Err() != nil {
			return PolicyDecision{Action: "stop", Reason: "response_started_or_client_gone", Source: "system"}
		}
		if common.GetContextKeyString(c, constant.ContextKeyPreviousResponseID) != "" || common.GetContextKeyInt(c, constant.ContextKeyResponsesBoundChannel) != 0 {
			return PolicyDecision{Action: "stop", Reason: "responses_continuation", Source: "routing"}
		}
		if !common.GetContextKeyBool(c, constant.ContextKeyStripEncryptedContent) {
			return PolicyDecision{Action: "retry", Reason: "strip_invalid_encrypted_content", Source: "routing"}
		}
		if !common.GetContextKeyBool(c, constant.ContextKeyEncryptedContentFallback) &&
			!ShouldSkipRetryAfterChannelAffinityFailure(c) &&
			!GetChannelConstraints(c).SuppressesRetry() {
			return PolicyDecision{Action: "retry", Reason: "encrypted_content_fallback", Source: "routing"}
		}
		return PolicyDecision{Action: "stop", Reason: "invalid_encrypted_content_exhausted", Source: "routing"}
	}
	if common.GetContextKeyInt(c, constant.ContextKeyResponsesBoundChannel) > 0 {
		return PolicyDecision{Action: "stop", Reason: "responses_continuation", Source: "routing"}
	}
	if ShouldSkipRetryAfterChannelAffinityFailure(c) {
		source := RequestPolicy(c).SessionModeSource
		if source == "" {
			source = "session_rule"
		}
		return PolicyDecision{Action: "stop", Reason: "strict_session", Source: source}
	}
	if GetChannelConstraints(c).SuppressesRetry() {
		return PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}
	}
	if types.IsChannelError(err) {
		return PolicyDecision{Action: "retry", Reason: "channel_error", Source: "system"}
	}
	if types.IsSkipRetryError(err) {
		return PolicyDecision{Action: "stop", Reason: "non_retryable_error", Source: "system"}
	}
	if retryTimes <= 0 {
		return PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}
	}
	code := err.StatusCode
	if code >= 200 && code < 300 {
		return PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}
	}
	if code < 100 || code > 599 {
		return PolicyDecision{Action: "retry", Reason: "unrecognized_status", Source: "system"}
	}
	if operation_setting.IsAlwaysSkipRetryCode(err.GetErrorCode()) || operation_setting.IsAlwaysSkipRetryStatusCode(code) {
		return PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}
	}
	if operation_setting.ShouldRetryByStatusCode(code) {
		return PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "global"}
	}
	return PolicyDecision{Action: "stop", Reason: "status_not_retryable", Source: "global"}
}

func ShouldRetryRelayError(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	return DecideRelayRetry(c, openaiErr, retryTimes).Action == "retry"
}

func ProcessChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if err == nil {
		return
	}
	upstreamURLs := common.UpstreamAddresses(c)
	logger.LogError(c, common.LogText("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.MaskSensitiveErrorWithStatusCode(upstreamURLs...))))
	if IsSessionOverloadError(err) {
		RecordSessionOverloadFailure(c)
	}
	if err.GetErrorCode() == ErrorCodePreOutputOverload {
		if !ChannelSkipsOverloadCooldown(c, relayInfo) {
			SetChannelCooldown(channelError.ChannelId, DefaultOverloadCooldown)
		}
	} else {
		if IsAccountCapacityUnavailable(err) {
			SetChannelCooldown(channelError.ChannelId, CapacityCooldownDuration(err))
		}
		upstream, _ := err.RelayError.(types.OpenAIError)
		code := string(err.GetErrorCode())
		message := upstream.Message
		if message == "" {
			message = err.Error()
		}
		checkCPR := !channelError.IsMultiKey && cpr.status.AutoLinkage && RelayErrorSource(err) == "upstream" && isCPRQuotaSignal(code, upstream.Type, message)
		if channelError.AutoBan {
			disable := ShouldDisableChannel(err)
			checkZhipu := channelError.ChannelType == constant.ChannelTypeZhipu_v4 && RelayErrorSource(err) == "upstream"
			frequency, quota, zhipuExpired := false, false, false
			if checkZhipu {
				zhipuExpired = isZhipuPlanExpiredSignal(code, upstream.Type, message)
				if !zhipuExpired {
					frequency, quota = zhipuRelayLimitSignals(code, upstream.Type, message)
				}
			}
			checkZhipuQuota := quota && !channelError.IsMultiKey && zhipu.enabled && zhipu.autoLinkage
			disableZhipuExpired := zhipuExpired && zhipu.enabled && zhipu.autoLinkage
			if !frequency && (checkCPR || checkZhipuQuota || disableZhipuExpired || disable) {
				reason := err.MaskSensitiveErrorWithStatusCode(upstreamURLs...)
				gopool.Go(func() {
					if disableZhipuExpired {
						DisableChannel(channelError, "GLM Coding Plan expired (1309): "+zhipuRedactor(channelError.UsingKey).Replace(reason))
						return
					}
					if checkZhipuQuota && handleZhipuRelayQuota(channelError) {
						return
					}
					if checkCPR && refreshCPRAfterQuotaError(channelError.ChannelId, code, upstream.Type, message) {
						return
					}
					if disable {
						if checkZhipu {
							reason = zhipuRedactor(channelError.UsingKey).Replace(reason)
						}
						DisableChannel(channelError, reason)
					}
				})
			}
		} else if checkCPR {
			gopool.Go(func() {
				refreshCPRAfterQuotaError(channelError.ChannelId, code, upstream.Type, message)
			})
		}
	}

	RecordRelayErrorLog(c, channelError.ChannelId, err, relayInfo)
}

func isCPRQuotaSignal(code, kind, message string) bool {
	message = strings.ToLower(message)
	if strings.Contains(message, "no eligible account") || strings.Contains(message, "no eligible gateway account has quota") {
		return true
	}
	for _, value := range []string{code, kind} {
		switch value {
		case "quota_exhausted", "insufficient_quota", "usage_limit_reached", "account_pool_quota_exhausted":
			return true
		}
	}
	return false
}

// isZhipuPlanExpiredSignal matches Zhipu Coding Plan subscription expiry (code 1309).
// Zhipu's quota telemetry API continues returning HTTP 200 with normal window usage
// after a Coding Plan expires, so expiry must auto-disable directly instead of
// delegating to quota telemetry linkage (and must not be auto-re-enabled by it).
func isZhipuPlanExpiredSignal(code, kind, message string) bool {
	if strings.TrimSpace(code) == "1309" {
		return true
	}
	text := strings.ToLower(strings.Join([]string{code, kind, message}, " "))
	if strings.Contains(text, "[1309]") ||
		strings.Contains(text, "套餐已到期") ||
		strings.Contains(text, "套餐已过期") {
		return true
	}
	return strings.Contains(text, "coding plan") &&
		(strings.Contains(text, "expired") || strings.Contains(text, "已到期") || strings.Contains(text, "已过期"))
}

// Zhipu can return the same HTTP status for provider overload and an
// exhausted subscription window. The provider code takes precedence over text.
func zhipuRelayLimitSignals(code, kind, message string) (frequency, quota bool) {
	switch strings.TrimSpace(code) {
	case "1302", "1303", "1305":
		return true, false
	case "1308", "1310", "1113":
		return false, true
	}
	text := strings.ToLower(strings.Join([]string{code, kind, message}, " "))
	frequency = slices.ContainsFunc([]string{
		"速率限制", "请求频率", "访问频率", "访问量过大", "too many requests",
		"rate limit", "rate_limit_exceeded", "overloaded",
	}, func(marker string) bool { return strings.Contains(text, marker) })
	quota = !frequency && slices.ContainsFunc([]string{
		"额度", "已用尽", "用完", "quota", "usage limit", "insufficient",
	}, func(marker string) bool { return strings.Contains(text, marker) })
	return frequency, quota
}

func handleZhipuRelayQuota(channelError types.ChannelError) bool {
	s := zhipu
	if !s.enabled || !s.autoLinkage {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), zhipuLogReadTimeout+zhipuProbeTimeout)
	defer cancel()
	result, err := s.sync(ctx, channelError.ChannelId, &channelError.UsingKey)
	return err == nil && result.quotaHandled
}

func resolveRelayErrorLogGroup(c *gin.Context, relayInfo *relaycommon.RelayInfo) string {
	if relayInfo != nil {
		if g := strings.TrimSpace(relayInfo.UsingGroup); g != "" && g != "auto" {
			return g
		}
	}
	if c != nil {
		if g := strings.TrimSpace(common.GetContextKeyString(c, constant.ContextKeyAutoGroup)); g != "" && g != "auto" {
			return g
		}
		if g := strings.TrimSpace(c.GetString("group")); g != "" {
			return g
		}
	}
	return ""
}

// RecordRelayErrorLog writes the error log of a failed relay request when
// error logs are on. channelId is 0 for a request that reached no channel.
func RecordRelayErrorLog(c *gin.Context, channelId int, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if !constant.ErrorLogEnabled || !types.IsRecordErrorLog(err) {
		return
	}
	userId := c.GetInt("id")
	tokenName := c.GetString("token_name")
	modelName := c.GetString("original_model")
	tokenId := c.GetInt("token_id")
	userGroup := resolveRelayErrorLogGroup(c, relayInfo)
	other := model.NewLogOther()
	if c.Request != nil && c.Request.URL != nil {
		other.SetPublic("request_path", c.Request.URL.Path)
	}
	other.SetPublic("error_type", err.GetErrorType())
	other.SetPublic("error_code", err.GetErrorCode())
	other.SetPublic("status_code", err.StatusCode)
	AppendRelayLogAdminInfo(c, relayInfo, other)
	appendRequestPluginRecord(relayInfo, other)
	AppendResponseModelLogInfo(relayInfo, other)
	AppendTaskPluginContextAuditInfo(c, other)
	startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
	if startTime.IsZero() {
		startTime = time.Now()
	}
	useTimeSeconds := int(time.Since(startTime).Seconds())
	model.RecordErrorLog(c, userId, channelId, modelName, tokenName, err.MaskSensitiveErrorWithStatusCode(common.UpstreamAddresses(c)...), tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
}
