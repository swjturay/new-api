package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	OtelRoutedViaGateway = "gateway"
	OtelRoutedViaBYOA    = "byoa"

	OtelEventTypeLLMRequest        = "llm.request"
	OtelEventTypeToolCall          = "tool.call"
	OtelEventTypeConversationStart = "conversation.start"
	OtelEventTypeAPIRequest        = "api.request"
	OtelEventTypeTurnTTFT          = "turn.ttft"

	OtelSourceCodexBYOA   = "codex_byoa"
	OtelSourceAntigravity = "antigravity"
	OtelSourceClaudeCode  = "claude_code"
	OtelSourceGeminiCLI   = "gemini_cli"
	OtelSourceExternal    = "external"

	gatewayBillFingerprintBucketSeconds   int64 = 30
	gatewayBillFingerprintTTL                   = 10 * time.Minute
	gatewayBillRedisHotWindowSeconds      int64 = 540
	gatewayBillDBFallbackWindowSeconds    int64 = 120
	otelBackfillSameSourceWindowSeconds   int64 = 60
)

// OtelTelemetryEvent persists normalized external agent OTel events into the
// existing PostgreSQL database (LOG_DB) for auditing and future analytics.
type OtelTelemetryEvent struct {
	EventID             string    `json:"event_id" gorm:"type:varchar(64);primaryKey"`
	OccurredAt          time.Time `json:"occurred_at" gorm:"index:idx_otel_occurred_at"`
	Source              string    `json:"source" gorm:"type:varchar(32);index:idx_otel_source"`
	RoutedVia           string    `json:"routed_via" gorm:"type:varchar(16);index:idx_otel_routed_via"`
	EventType           string    `json:"event_type" gorm:"type:varchar(64);index:idx_otel_event_type"`
	UserID              int       `json:"user_id" gorm:"index:idx_otel_user_time,priority:1"`
	Username            string    `json:"username" gorm:"type:varchar(64);index"`
	UserGroup           string    `json:"user_group" gorm:"type:varchar(64);index"`
	TokenID             int       `json:"token_id" gorm:"index;default:0"`
	SessionID           string    `json:"session_id" gorm:"type:varchar(128);index"`
	Model               string    `json:"model" gorm:"type:varchar(128);index"`
	BaseModel           string    `json:"base_model" gorm:"type:varchar(128);index"`
	ReasoningEffort     string    `json:"reasoning_effort" gorm:"type:varchar(32)"`
	PromptTokens        int       `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens    int       `json:"completion_tokens" gorm:"default:0"`
	CacheReadTokens     int       `json:"cache_read_tokens" gorm:"default:0"`
	CacheCreationTokens int       `json:"cache_creation_tokens" gorm:"default:0"`
	ReasoningTokens     int       `json:"reasoning_tokens" gorm:"default:0"`
	DisplayQuota        int       `json:"display_quota" gorm:"default:0"`
	TTFTMs              int       `json:"ttft_ms" gorm:"default:0"`
	DurationMs          int       `json:"duration_ms" gorm:"default:0"`
	StatusCode          int       `json:"status_code" gorm:"default:0"`
	ErrorCode           string    `json:"error_code" gorm:"type:varchar(64)"`
	ToolName            string    `json:"tool_name" gorm:"type:varchar(64)"`
	ToolSuccess         *bool     `json:"tool_success"`
	Attributes          string    `json:"attributes" gorm:"type:text"`
	CreatedAt           int64     `json:"created_at" gorm:"bigint;index:idx_otel_user_time,priority:2"`
}

func (OtelTelemetryEvent) TableName() string {
	return "otel_telemetry_events"
}

// NormalizeOtelBaseModel strips any single/nested slash prefix (e.g.
// "aigw/gpt-6.3-astra" -> "gpt-6.3-astra") strictly for aligning model names
// with New API logs and ratio tables.
func NormalizeOtelBaseModel(model string) string {
	m := strings.TrimSpace(model)
	if idx := strings.LastIndex(m, "/"); idx >= 0 && idx+1 < len(m) {
		m = strings.TrimSpace(m[idx+1:])
	}
	return m
}

var otelTrailingEffortSuffixes = []string{
	"-minimal",
	"-low",
	"-medium",
	"-high",
	"-xhigh",
	"-max",
	"-thinking",
}

// SplitOtelModelAndEffort normalizes an external agent model ID by stripping
// any slash prefix, extracting a trailing reasoning/effort suffix (e.g.
// "-high", "-medium", "-low", "-thinking"), and removing Antigravity's
// internal "-tiered" routing marker.
func SplitOtelModelAndEffort(rawModel string) (string, string) {
	base := NormalizeOtelBaseModel(rawModel)
	if base == "" {
		return "", ""
	}
	effort := ""
	lower := strings.ToLower(base)
	for _, suf := range otelTrailingEffortSuffixes {
		if len(lower) > len(suf) && strings.HasSuffix(lower, suf) {
			effort = suf[1:]
			base = strings.TrimSpace(base[:len(base)-len(suf)])
			lower = strings.ToLower(base)
			break
		}
	}
	if len(lower) > len("-tiered") && strings.HasSuffix(lower, "-tiered") {
		base = strings.TrimSpace(base[:len(base)-len("-tiered")])
	}
	return base, effort
}

func gatewayBillFingerprintKey(userId int, baseModel string, promptTokens, completionTokens int, bucket int64) string {
	return fmt.Sprintf("gw:bill:%d:%s:%d:%d:%d", userId, baseModel, promptTokens, completionTokens, bucket)
}

var gatewayBillConsumeLua = redis.NewScript(`
local v = tonumber(redis.call('GET', KEYS[1]) or '0')
if v > 0 then
	redis.call('DECR', KEYS[1])
	return 1
end
return 0
`)

// RecordGatewayBillFingerprint records a short-lived refcounted fingerprint in
// Redis whenever New API logs a real proxied consume request, enabling OTel
// ingestion to detect and skip requests already billed through ai.2ray.wang.
func RecordGatewayBillFingerprint(userId int, modelName string, promptTokens, completionTokens int, timestamp int64) {
	if userId <= 0 || (promptTokens <= 0 && completionTokens <= 0) {
		return
	}
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	baseModel := NormalizeOtelBaseModel(modelName)
	if baseModel == "" {
		return
	}
	if timestamp <= 0 {
		timestamp = common.GetTimestamp()
	}
	bucket := timestamp / gatewayBillFingerprintBucketSeconds
	key := gatewayBillFingerprintKey(userId, baseModel, promptTokens, completionTokens, bucket)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	pipe := common.RDB.Pipeline()
	pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, gatewayBillFingerprintTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		common.SysLog(common.LogText("otel: failed to record gateway bill fingerprint: %s", err.Error()))
	}
}

// ConsumeGatewayBillFingerprint checks whether a matching gateway consume
// request occurred within +/-1 30-second bucket in Redis (decrementing its
// refcount on match). For historical/backfill events older than the Redis TTL
// hot window, or when Redis is disabled/unavailable, it falls back to checking
// matching non-external consume logs in LOG_DB.
func ConsumeGatewayBillFingerprint(userId int, modelName string, promptTokens, completionTokens int, timestamp int64, forceDBFallback bool) bool {
	if userId <= 0 || (promptTokens <= 0 && completionTokens <= 0) {
		return false
	}
	baseModel := NormalizeOtelBaseModel(modelName)
	if baseModel == "" {
		return false
	}
	now := common.GetTimestamp()
	if timestamp <= 0 {
		timestamp = now
	}
	bucket := timestamp / gatewayBillFingerprintBucketSeconds
	withinRedisHotWindow := !forceDBFallback && (now-timestamp) <= gatewayBillRedisHotWindowSeconds && (timestamp-now) <= gatewayBillRedisHotWindowSeconds

	if withinRedisHotWindow && common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		redisFailed := false
		for _, b := range []int64{bucket, bucket - 1, bucket + 1} {
			key := gatewayBillFingerprintKey(userId, baseModel, promptTokens, completionTokens, b)
			res, err := gatewayBillConsumeLua.Run(ctx, common.RDB, []string{key}).Int()
			if err != nil {
				common.SysLog(common.LogText("otel: gateway bill fingerprint redis check failed: %s", err.Error()))
				redisFailed = true
				break
			}
			if res == 1 {
				return true
			}
		}
		if !redisFailed {
			return false
		}
	}

	return hasRecentGatewayConsumeLogInDB(userId, baseModel, promptTokens, completionTokens, timestamp)
}

// HasMatchingOtelTelemetryEvent checks whether a backfill event already matches
// an existing OTel telemetry record from the same user/source/session/model/tokens
// within +/-60 seconds (e.g. a Codex turn previously captured via live OTLP with
// a slightly different millisecond timestamp than local rollout JSONL).
func HasMatchingOtelTelemetryEvent(ev *OtelTelemetryEvent) (bool, error) {
	if LOG_DB == nil || ev == nil || ev.UserID <= 0 {
		return false, nil
	}
	start := ev.OccurredAt.Add(-time.Duration(otelBackfillSameSourceWindowSeconds) * time.Second)
	end := ev.OccurredAt.Add(time.Duration(otelBackfillSameSourceWindowSeconds) * time.Second)
	q := LOG_DB.Model(&OtelTelemetryEvent{}).
		Where("user_id = ? AND source = ? AND event_type = ? AND base_model = ? AND prompt_tokens = ? AND completion_tokens = ? AND occurred_at >= ? AND occurred_at <= ?",
			ev.UserID, ev.Source, ev.EventType, ev.BaseModel, ev.PromptTokens, ev.CompletionTokens, start, end)
	if strings.TrimSpace(ev.SessionID) != "" {
		q = q.Where("session_id = ?", ev.SessionID)
	}
	var count int64
	err := q.Limit(1).Count(&count).Error
	return count > 0, err
}

func hasRecentGatewayConsumeLogInDB(userId int, baseModel string, promptTokens, completionTokens int, timestamp int64) bool {
	if LOG_DB == nil {
		return false
	}
	start := timestamp - gatewayBillDBFallbackWindowSeconds
	end := timestamp + gatewayBillDBFallbackWindowSeconds
	var count int64
	err := LOG_DB.Model(&Log{}).
		Where("type = ? AND user_id = ? AND created_at >= ? AND created_at <= ? AND prompt_tokens = ? AND completion_tokens = ? AND (model_name = ? OR model_name LIKE ?) AND (request_id = '' OR request_id NOT LIKE 'ext-%')",
			LogTypeConsume, userId, start, end, promptTokens, completionTokens, baseModel, "%/"+baseModel).
		Count(&count).Error
	if err != nil {
		common.SysLog(common.LogText("otel: gateway bill DB fallback check failed: %s", err.Error()))
		return false
	}
	return count > 0
}

// InsertOtelTelemetryEvent inserts a normalized OTel event idempotently by
// event_id. inserted is false when the event already existed.
func InsertOtelTelemetryEvent(ev *OtelTelemetryEvent) (bool, error) {
	if LOG_DB == nil {
		return false, errors.New("LOG_DB is not initialized")
	}
	if ev == nil || strings.TrimSpace(ev.EventID) == "" {
		return false, errors.New("otel telemetry event_id is required")
	}
	if ev.CreatedAt == 0 {
		ev.CreatedAt = common.GetTimestamp()
	}
	tx := LOG_DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "event_id"}},
		DoNothing: true,
	}).Create(ev)
	if tx.Error != nil {
		return false, tx.Error
	}
	return tx.RowsAffected > 0, nil
}

// HasConsumeLogByRequestID checks if a consume log with the given request_id
// already exists, providing an extra idempotency guard for external backfills.
func HasConsumeLogByRequestID(requestID string) (bool, error) {
	if LOG_DB == nil || strings.TrimSpace(requestID) == "" {
		return false, nil
	}
	var count int64
	err := LOG_DB.Model(&Log{}).
		Where("request_id = ? AND type = ?", requestID, LogTypeConsume).
		Limit(1).
		Count(&count).Error
	return count > 0, err
}

var (
	externalOtelChannelCacheMu sync.RWMutex
	externalOtelChannelCache   = map[string]int{}
)

// ResetExternalOtelChannelCache clears the virtual channel ID cache (for tests).
func ResetExternalOtelChannelCache() {
	externalOtelChannelCacheMu.Lock()
	externalOtelChannelCache = map[string]int{}
	externalOtelChannelCacheMu.Unlock()
}

// InitCommonColumnsForTest refreshes package column quotes after test DB type changes.
func InitCommonColumnsForTest() {
	initCol()
}

func ExternalOtelChannelName(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case OtelSourceCodexBYOA:
		return "external-codex-byoa"
	case OtelSourceAntigravity:
		return "external-antigravity"
	case OtelSourceClaudeCode:
		return "external-claude-code"
	case OtelSourceGeminiCLI:
		return "external-gemini-cli"
	default:
		return "external-otel-byoa"
	}
}

// EnsureExternalOtelChannel resolves or auto-creates a manually disabled
// virtual channel used solely to tag external BYOA logs in New API dashboards.
func EnsureExternalOtelChannel(source string) (int, string, error) {
	name := ExternalOtelChannelName(source)

	externalOtelChannelCacheMu.RLock()
	if id, ok := externalOtelChannelCache[name]; ok && id > 0 {
		externalOtelChannelCacheMu.RUnlock()
		return id, name, nil
	}
	externalOtelChannelCacheMu.RUnlock()

	if DB == nil {
		return 0, name, errors.New("DB is not initialized")
	}

	var ch Channel
	err := DB.Where("name = ?", name).First(&ch).Error
	if err == nil && ch.Id > 0 {
		externalOtelChannelCacheMu.Lock()
		externalOtelChannelCache[name] = ch.Id
		externalOtelChannelCacheMu.Unlock()
		return ch.Id, name, nil
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, name, err
	}

	// Create as manually disabled so it can never be selected for routing.
	zeroPriority := int64(0)
	zeroWeight := uint(0)
	autoBanOff := 0
	remark := "Virtual channel for external OTel BYOA telemetry (disabled for routing)"
	ch = Channel{
		Type:        constant.ChannelTypeOpenAI,
		Key:         "external-otel-byoa-placeholder",
		Status:      common.ChannelStatusManuallyDisabled,
		Name:        name,
		Weight:      &zeroWeight,
		Priority:    &zeroPriority,
		AutoBan:     &autoBanOff,
		CreatedTime: common.GetTimestamp(),
		Group:       "default",
		Models:      "",
		Remark:      &remark,
	}
	if err := DB.Create(&ch).Error; err != nil {
		// Handle concurrent creation race cleanly.
		var existing Channel
		if lookupErr := DB.Where("name = ?", name).First(&existing).Error; lookupErr == nil && existing.Id > 0 {
			ch = existing
		} else {
			return 0, name, err
		}
	}

	externalOtelChannelCacheMu.Lock()
	externalOtelChannelCache[name] = ch.Id
	externalOtelChannelCacheMu.Unlock()
	return ch.Id, name, nil
}

// ExternalOtelConsumeLogParams describes a single BYOA LLM event written into
// New API logs + quota_data WITHOUT deducting user or token balance.
type ExternalOtelConsumeLogParams struct {
	EventID             string
	UserID              int
	Username            string
	Group               string
	TokenID             int
	TokenName           string
	ChannelID           int
	ModelName           string
	PromptTokens        int
	CompletionTokens    int
	CacheReadTokens     int
	CacheCreationTokens int
	ReasoningTokens     int
	ReasoningEffort     string
	DisplayQuota        int
	UseTimeSeconds      int
	CreatedAt           int64
	Source              string
	SessionID           string
	PricingUnconfigured bool
}

// RecordExternalOtelConsumeLog persists a BYOA usage event into logs and
// quota_data strictly for visibility/reporting, never modifying users.quota or
// tokens.remain_quota and never emitting a gateway bill fingerprint.
func RecordExternalOtelConsumeLog(params ExternalOtelConsumeLogParams) error {
	if !common.LogConsumeEnabled {
		return nil
	}
	if params.CreatedAt <= 0 {
		params.CreatedAt = common.GetTimestamp()
	}

	other := NewLogOther()
	other.SetPublic("external_byoa", true)
	other.SetPublic("billing_deducted", false)
	other.SetPublic("external_source", params.Source)
	if params.SessionID != "" {
		other.SetPublic("session_id", params.SessionID)
	}
	if params.CacheReadTokens > 0 {
		other.SetPublic("cache_tokens", params.CacheReadTokens)
	}
	if params.CacheCreationTokens > 0 {
		other.SetPublic("cache_write_tokens", params.CacheCreationTokens)
	}
	if params.ReasoningTokens > 0 {
		other.SetPublic("reasoning_tokens", params.ReasoningTokens)
	}
	if params.ReasoningEffort != "" {
		other.SetPublic("reasoning_effort", params.ReasoningEffort)
	}
	if params.PricingUnconfigured {
		other.SetPublic("pricing_unconfigured", true)
	}

	logEntry := &Log{
		UserId:           params.UserID,
		Username:         params.Username,
		CreatedAt:        params.CreatedAt,
		Type:             LogTypeConsume,
		Content:          fmt.Sprintf("external %s telemetry (no balance deduction)", params.Source),
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.DisplayQuota,
		ChannelId:        params.ChannelID,
		TokenId:          params.TokenID,
		UseTime:          params.UseTimeSeconds,
		IsStream:         true,
		Group:            params.Group,
		RequestId:        params.EventID,
		Other:            other.JSONString(),
	}
	if err := createLog(logEntry); err != nil {
		return err
	}

	if common.DataExportEnabled {
		LogQuotaData(QuotaDataLogParams{
			UserID:              params.UserID,
			Username:            params.Username,
			ModelName:           params.ModelName,
			Quota:               params.DisplayQuota,
			CreatedAt:           params.CreatedAt,
			TokenUsed:           params.PromptTokens + params.CompletionTokens,
			CacheReadTokens:     int64(params.CacheReadTokens),
			CacheCreationTokens: int64(params.CacheCreationTokens),
			UseGroup:            params.Group,
			TokenID:             params.TokenID,
			ChannelID:           params.ChannelID,
			NodeName:            common.NodeName,
		})
	}
	return nil
}
