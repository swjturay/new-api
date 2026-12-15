package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/shopspring/decimal"
)

// OTLP-HTTP JSON request types (subset sufficient for /v1/logs ingestion).
type OtlpExportLogsRequest struct {
	ResourceLogs []OtlpResourceLogs `json:"resourceLogs"`
}

type OtlpResourceLogs struct {
	Resource  *OtlpResource   `json:"resource,omitempty"`
	ScopeLogs []OtlpScopeLogs `json:"scopeLogs"`
}

type OtlpResource struct {
	Attributes []OtlpKeyValue `json:"attributes"`
}

type OtlpScopeLogs struct {
	Scope      *OtlpInstrumentationScope `json:"scope,omitempty"`
	LogRecords []OtlpLogRecord           `json:"logRecords"`
}

type OtlpInstrumentationScope struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type OtlpLogRecord struct {
	TimeUnixNano         any            `json:"timeUnixNano,omitempty"`
	ObservedTimeUnixNano any            `json:"observedTimeUnixNano,omitempty"`
	SeverityText         string         `json:"severityText,omitempty"`
	Body                 *OtlpAnyValue  `json:"body,omitempty"`
	Attributes           []OtlpKeyValue `json:"attributes,omitempty"`
}

type OtlpKeyValue struct {
	Key   string       `json:"key"`
	Value OtlpAnyValue `json:"value"`
}

type OtlpAnyValue struct {
	StringValue *string `json:"stringValue,omitempty"`
	IntValue    any     `json:"intValue,omitempty"`
	DoubleValue any     `json:"doubleValue,omitempty"`
	BoolValue   *bool   `json:"boolValue,omitempty"`
}

type OtelIngestSummary struct {
	Received       int `json:"received"`
	DroppedNoise   int `json:"dropped_noise"`
	Inserted       int `json:"inserted"`
	Deduplicated   int `json:"deduplicated"`
	GatewaySkipped int `json:"gateway_skipped"`
	BYOARecorded   int `json:"byoa_recorded"`
	Errors         int `json:"errors"`
}

type OtelUserIdentity struct {
	UserID    int    `json:"user_id"`
	Username  string `json:"username"`
	UserGroup string `json:"user_group"`
	TokenID   int    `json:"token_id"`
	TokenName string `json:"token_name"`
}

// ResolveOtelClientToken validates a user's existing New API sk-... token and
// returns authoritative user & department group attribution for otel-auth-sidecar.
func ResolveOtelClientToken(rawToken string) (*OtelUserIdentity, error) {
	key := strings.TrimSpace(rawToken)
	if len(key) >= 7 && strings.EqualFold(key[:7], "Bearer ") {
		key = strings.TrimSpace(key[7:])
	}
	key = strings.TrimPrefix(key, "sk-")
	if idx := strings.Index(key, "-"); idx > 0 {
		key = key[:idx]
	}
	tok, err := model.ValidateUserToken(key)
	if err != nil {
		return nil, err
	}
	user, err := model.GetUserById(tok.UserId, false)
	if err != nil {
		return nil, err
	}
	if user.Status != common.UserStatusEnabled {
		return nil, model.ErrTokenInvalid
	}
	group := strings.TrimSpace(tok.Group)
	if group == "" {
		group = strings.TrimSpace(user.Group)
	}
	if group == "" {
		group = "default"
	}
	return &OtelUserIdentity{
		UserID:    user.Id,
		Username:  user.Username,
		UserGroup: group,
		TokenID:   tok.Id,
		TokenName: tok.Name,
	}, nil
}

// CalculateOtelDisplayQuota computes a display-only Quota value using New API's
// standard model pricing/ratios with group_ratio = 1.0. It never deducts any
// user or token balance. When the model is not configured, it returns
// (0, true) so ingestion is never blocked.
func CalculateOtelDisplayQuota(baseModel string, promptTokens, completionTokens, cacheReadTokens, cacheCreationTokens int, uncachedInputSemantic bool) (int, bool) {
	m := model.NormalizeOtelBaseModel(baseModel)
	if m == "" {
		return 0, true
	}

	baseInput := max(promptTokens-cacheReadTokens-cacheCreationTokens, 0)

	// 1. Prefer tiered_expr billing when configured for this model (e.g. gpt-6.2-sol, gpt-6.3-astra).
	if billing_setting.GetBillingMode(m) == billing_setting.BillingModeTieredExpr {
		if exprStr, ok := billing_setting.GetBillingExpr(m); ok && strings.TrimSpace(exprStr) != "" {
			snap := &billingexpr.BillingSnapshot{
				ExprString:   exprStr,
				ExprHash:     billingexpr.ExprHashString(exprStr),
				GroupRatio:   1.0,
				QuotaPerUnit: common.QuotaPerUnit,
			}
			params := billingexpr.TokenParams{
				P:   float64(baseInput),
				C:   float64(max(completionTokens, 0)),
				Len: float64(max(promptTokens, 0)),
				CR:  float64(max(cacheReadTokens, 0)),
				CC:  float64(max(cacheCreationTokens, 0)),
			}
			if res, err := billingexpr.ComputeTieredQuota(snap, params); err == nil {
				q := res.ActualQuotaAfterGroup
				if q <= 0 && (promptTokens > 0 || completionTokens > 0) {
					q = 1
				}
				return q, false
			}
		}
	}

	if modelPrice, usePrice := ratio_setting.GetModelPrice(m, false); usePrice && modelPrice > 0 {
		dQuota := decimal.NewFromFloat(modelPrice).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
		q, _ := common.QuotaFromDecimalChecked(dQuota)
		return q, false
	}

	modelRatio, ok, _ := ratio_setting.GetModelRatio(m)
	if !ok {
		return 0, true
	}
	if modelRatio <= 0 {
		return 0, false
	}

	completionRatio := ratio_setting.GetCompletionRatio(m)
	cacheRatio, hasCacheRatio := ratio_setting.GetCacheRatio(m)
	if !hasCacheRatio {
		cacheRatio = 1.0
	}
	cacheCreateRatio, hasCreateCacheRatio := ratio_setting.GetCreateCacheRatio(m)
	if !hasCreateCacheRatio {
		cacheCreateRatio = 1.0
	}
	_ = uncachedInputSemantic

	dBase := decimal.NewFromInt(int64(baseInput))
	dCacheRead := decimal.NewFromInt(int64(max(cacheReadTokens, 0))).Mul(decimal.NewFromFloat(cacheRatio))
	dCacheCreate := decimal.NewFromInt(int64(max(cacheCreationTokens, 0))).Mul(decimal.NewFromFloat(cacheCreateRatio))
	dPrompt := dBase.Add(dCacheRead).Add(dCacheCreate)
	dCompletion := decimal.NewFromInt(int64(max(completionTokens, 0))).Mul(decimal.NewFromFloat(completionRatio))

	dTotal := dPrompt.Add(dCompletion).Mul(decimal.NewFromFloat(modelRatio))
	if dTotal.LessThanOrEqual(decimal.Zero) && (promptTokens > 0 || completionTokens > 0) {
		dTotal = decimal.NewFromInt(1)
	}
	q, _ := common.QuotaFromDecimalChecked(dTotal)
	return q, false
}

// IngestOtelLogs processes an OTLP-HTTP JSON logs batch forwarded from
// otel-collector-contrib, persists all normalized events to PostgreSQL
// (otel_telemetry_events), and backfills non-gateway (BYOA) LLM billing events
// into New API logs + quota_data without deducting balances.
func IngestOtelLogs(req *OtlpExportLogsRequest) OtelIngestSummary {
	summary := OtelIngestSummary{}
	if req == nil {
		return summary
	}

	for _, rl := range req.ResourceLogs {
		resAttrs := otlpAttrsToMap(nil)
		if rl.Resource != nil {
			resAttrs = otlpAttrsToMap(rl.Resource.Attributes)
		}
		identity := extractIdentityFromResource(resAttrs)

		for _, sl := range rl.ScopeLogs {
			for _, lr := range sl.LogRecords {
				summary.Received++
				ev, uncachedSemantic, isBackfill, keep := normalizeOtelLogRecord(resAttrs, identity, lr)
				if !keep {
					summary.DroppedNoise++
					continue
				}
				if ev.UserID <= 0 {
					summary.Errors++
					continue
				}

				isBillingLLM := ev.EventType == model.OtelEventTypeLLMRequest && (ev.PromptTokens > 0 || ev.CompletionTokens > 0)
				pricingUnconfigured := false

				if isBackfill && isBillingLLM {
					dup, dupErr := model.HasMatchingOtelTelemetryEvent(ev)
					if dupErr != nil {
						common.SysError(common.LogText("otel: failed to check backfill duplicate for %s: %s", ev.EventID, dupErr.Error()))
						summary.Errors++
						continue
					}
					if dup {
						summary.Deduplicated++
						continue
					}
				}

				if isBillingLLM {
					if model.ConsumeGatewayBillFingerprint(ev.UserID, ev.BaseModel, ev.PromptTokens, ev.CompletionTokens, ev.OccurredAt.Unix(), isBackfill) {
						ev.RoutedVia = model.OtelRoutedViaGateway
						summary.GatewaySkipped++
					} else {
						ev.RoutedVia = model.OtelRoutedViaBYOA
						ev.DisplayQuota, pricingUnconfigured = CalculateOtelDisplayQuota(
							ev.BaseModel,
							ev.PromptTokens,
							ev.CompletionTokens,
							ev.CacheReadTokens,
							ev.CacheCreationTokens,
							uncachedSemantic,
						)
					}
				} else {
					ev.RoutedVia = model.OtelRoutedViaBYOA
				}

				inserted, err := model.InsertOtelTelemetryEvent(ev)
				if err != nil {
					common.SysError(common.LogText("otel: failed to insert telemetry event %s: %s", ev.EventID, err.Error()))
					summary.Errors++
					continue
				}
				if !inserted {
					summary.Deduplicated++
					continue
				}
				summary.Inserted++

				if isBillingLLM && ev.RoutedVia == model.OtelRoutedViaBYOA {
					exists, checkErr := model.HasConsumeLogByRequestID(ev.EventID)
					if checkErr != nil {
						common.SysError(common.LogText("otel: failed to check duplicate consume log %s: %s", ev.EventID, checkErr.Error()))
						summary.Errors++
						continue
					}
					if exists {
						continue
					}
					chID, _, chErr := model.EnsureExternalOtelChannel(ev.Source)
					if chErr != nil {
						common.SysError(common.LogText("otel: failed to ensure virtual channel for %s: %s", ev.Source, chErr.Error()))
						summary.Errors++
						continue
					}
					useTimeSec := ev.DurationMs / 1000
					if useTimeSec == 0 && ev.TTFTMs > 0 {
						useTimeSec = ev.TTFTMs / 1000
					}
					logErr := model.RecordExternalOtelConsumeLog(model.ExternalOtelConsumeLogParams{
						EventID:             ev.EventID,
						UserID:              ev.UserID,
						Username:            ev.Username,
						Group:               ev.UserGroup,
						TokenID:             ev.TokenID,
						TokenName:           identity.TokenName,
						ChannelID:           chID,
						ModelName:           ev.BaseModel,
						PromptTokens:        ev.PromptTokens,
						CompletionTokens:    ev.CompletionTokens,
						CacheReadTokens:     ev.CacheReadTokens,
						CacheCreationTokens: ev.CacheCreationTokens,
						ReasoningTokens:     ev.ReasoningTokens,
						ReasoningEffort:     ev.ReasoningEffort,
						DisplayQuota:        ev.DisplayQuota,
						UseTimeSeconds:      useTimeSec,
						CreatedAt:           ev.OccurredAt.Unix(),
						Source:              ev.Source,
						SessionID:           ev.SessionID,
						PricingUnconfigured: pricingUnconfigured,
					})
					if logErr != nil {
						common.SysError(common.LogText("otel: failed to record external consume log %s: %s", ev.EventID, logErr.Error()))
						summary.Errors++
						continue
					}
					summary.BYOARecorded++
				}
			}
		}
	}

	return summary
}

func extractIdentityFromResource(resAttrs map[string]any) OtelUserIdentity {
	group := attrString(resAttrs, "ai.user.group")
	if group == "" {
		group = "default"
	}
	return OtelUserIdentity{
		UserID:    attrInt(resAttrs, "ai.user.id"),
		Username:  attrString(resAttrs, "ai.user.name"),
		UserGroup: group,
		TokenID:   attrInt(resAttrs, "ai.token.id"),
		TokenName: attrString(resAttrs, "ai.token.name"),
	}
}

func normalizeOtelLogRecord(resAttrs map[string]any, identity OtelUserIdentity, lr OtlpLogRecord) (*model.OtelTelemetryEvent, bool, bool, bool) {
	attrs := otlpAttrsToMap(lr.Attributes)
	isBackfill := attrBoolOr(attrs, "ai.backfill", false) || attrBoolOr(resAttrs, "ai.backfill", false)
	eventName := attrString(attrs, "event.name")
	if eventName == "" && lr.Body != nil && lr.Body.StringValue != nil {
		eventName = strings.TrimSpace(*lr.Body.StringValue)
	}
	serviceName := strings.ToLower(attrString(resAttrs, "service.name"))

	// Determine source
	source := strings.ToLower(attrString(attrs, "ai.source"))
	if source == "" {
		source = strings.ToLower(attrString(resAttrs, "ai.source"))
	}
	if source == "" {
		switch {
		case strings.HasPrefix(eventName, "codex.") || strings.Contains(serviceName, "codex"):
			source = model.OtelSourceCodexBYOA
		case strings.HasPrefix(eventName, "antigravity.") || strings.Contains(serviceName, "antigravity"):
			source = model.OtelSourceAntigravity
		case strings.HasPrefix(eventName, "claude_code.") || strings.Contains(serviceName, "claude"):
			source = model.OtelSourceClaudeCode
		case strings.HasPrefix(eventName, "gemini_cli.") || strings.Contains(serviceName, "gemini"):
			source = model.OtelSourceGeminiCLI
		default:
			source = model.OtelSourceExternal
		}
	}

	occurredAt := parseOtelTimestamp(attrs, lr)
	ev := &model.OtelTelemetryEvent{
		OccurredAt: occurredAt,
		Source:     source,
		UserID:     identity.UserID,
		Username:   identity.Username,
		UserGroup:  identity.UserGroup,
		TokenID:    identity.TokenID,
		SessionID:  firstNonEmpty(attrString(attrs, "conversation.id"), attrString(attrs, "gen_ai.conversation.id"), attrString(attrs, "session.id")),
		CreatedAt:  common.GetTimestamp(),
	}

	uncachedSemantic := false

	switch {
	// 1. Codex SSE / WebSocket token billing event
	case eventName == "codex.sse_event" || eventName == "codex.websocket_event":
		kind := attrString(attrs, "event.kind")
		_, hasInput := attrs["input_token_count"]
		_, hasOutput := attrs["output_token_count"]
		// Codex emits two response.completed records; only the one carrying
		// input_token_count/output_token_count has the real billing counters.
		if kind != "response.completed" || (!hasInput && !hasOutput) {
			return nil, false, false, false
		}
		ev.EventType = model.OtelEventTypeLLMRequest
		ev.Model = firstNonEmpty(attrString(attrs, "model"), attrString(attrs, "slug"))
		ev.BaseModel = model.NormalizeOtelBaseModel(ev.Model)
		ev.ReasoningEffort = firstNonEmpty(attrString(attrs, "model_reasoning_effort"), attrString(attrs, "reasoning_effort"))
		// Note: explicitly ignore tool_token_count (Codex sets it to input + output total).
		ev.PromptTokens = max(attrInt(attrs, "input_token_count"), 0)
		ev.CompletionTokens = max(attrInt(attrs, "output_token_count"), 0)
		ev.CacheReadTokens = max(attrInt(attrs, "cached_token_count"), 0)
		ev.CacheCreationTokens = max(attrInt(attrs, "cache_write_token_count"), 0)
		ev.ReasoningTokens = max(attrInt(attrs, "reasoning_token_count"), 0)
		ev.TTFTMs = max(attrInt(attrs, "ttft_ms"), 0)
		ev.DurationMs = max(attrInt(attrs, "duration_ms"), 0)

	// 2. Codex lifecycle / API / tool events (stored in otel_telemetry_events only)
	case eventName == "codex.conversation_starts":
		ev.EventType = model.OtelEventTypeConversationStart
		ev.Model = firstNonEmpty(attrString(attrs, "model"), attrString(attrs, "slug"))
		ev.BaseModel = model.NormalizeOtelBaseModel(ev.Model)
		ev.ReasoningEffort = attrString(attrs, "reasoning_effort")
	case eventName == "codex.api_request":
		ev.EventType = model.OtelEventTypeAPIRequest
		ev.Model = firstNonEmpty(attrString(attrs, "model"), attrString(attrs, "slug"))
		ev.BaseModel = model.NormalizeOtelBaseModel(ev.Model)
		ev.DurationMs = max(attrInt(attrs, "duration_ms"), 0)
		ev.StatusCode = attrInt(attrs, "http.response.status_code")
		ev.ErrorCode = attrString(attrs, "error.message")
		if len(ev.ErrorCode) > 64 {
			ev.ErrorCode = ev.ErrorCode[:64]
		}
	case eventName == "codex.turn_ttft":
		ev.EventType = model.OtelEventTypeTurnTTFT
		ev.Model = firstNonEmpty(attrString(attrs, "model"), attrString(attrs, "slug"))
		ev.BaseModel = model.NormalizeOtelBaseModel(ev.Model)
		ev.TTFTMs = max(attrInt(attrs, "duration_ms"), 0)
	case eventName == "codex.tool_decision" || eventName == "codex.tool_result":
		ev.EventType = model.OtelEventTypeToolCall
		ev.ToolName = firstNonEmpty(attrString(attrs, "tool_name"), attrString(attrs, "tool.name"))
		ev.DurationMs = max(attrInt(attrs, "duration_ms"), 0)
		if b, ok := attrBool(attrs, "success"); ok {
			ev.ToolSuccess = &b
		}

	// 3. Antigravity & standard GenAI inference events
	case eventName == "antigravity.planner_response" || eventName == "gen_ai.client.inference":
		ev.EventType = model.OtelEventTypeLLMRequest
		ev.Model = firstNonEmpty(attrString(attrs, "gen_ai.request.model"), attrString(attrs, "model"))
		baseModel, extractedEffort := model.SplitOtelModelAndEffort(ev.Model)
		ev.BaseModel = baseModel
		ev.ReasoningEffort = firstNonEmpty(
			attrString(attrs, "reasoning_effort"),
			attrString(attrs, "model_reasoning_effort"),
			extractedEffort,
		)
		uncachedInput := max(firstPositiveInt(attrs, "gen_ai.usage.input_tokens", "input_tokens"), 0)
		cacheRead := max(firstPositiveInt(attrs, "gen_ai.usage.cache_read.input_tokens", "cache_read_tokens"), 0)
		cacheCreate := max(firstPositiveInt(attrs, "gen_ai.usage.cache_creation.input_tokens", "cache_write_tokens", "cache_creation_tokens"), 0)
		outputTokens := max(firstPositiveInt(attrs, "gen_ai.usage.output_tokens", "output_tokens"), 0)
		if attrBoolOr(attrs, "ai.usage.input_includes_cache", false) {
			ev.PromptTokens = uncachedInput
			uncachedSemantic = false
		} else {
			// Antigravity transcript reports uncached input_tokens separately from cache_read_tokens.
			ev.PromptTokens = uncachedInput + cacheRead + cacheCreate
			uncachedSemantic = true
		}
		ev.CompletionTokens = outputTokens
		ev.CacheReadTokens = cacheRead
		ev.CacheCreationTokens = cacheCreate
		ev.DurationMs = max(attrInt(attrs, "duration_ms"), 0)

	// 4. Claude Code native OTLP log event
	case eventName == "claude_code.api_request":
		ev.EventType = model.OtelEventTypeLLMRequest
		ev.Model = firstNonEmpty(attrString(attrs, "model"), attrString(attrs, "gen_ai.request.model"))
		ev.BaseModel = model.NormalizeOtelBaseModel(ev.Model)
		uncachedInput := max(attrInt(attrs, "input_tokens"), 0)
		cacheRead := max(attrInt(attrs, "cache_read_tokens"), 0)
		cacheCreate := max(attrInt(attrs, "cache_creation_tokens"), 0)
		ev.PromptTokens = uncachedInput + cacheRead + cacheCreate
		ev.CompletionTokens = max(attrInt(attrs, "output_tokens"), 0)
		ev.CacheReadTokens = cacheRead
		ev.CacheCreationTokens = cacheCreate
		ev.DurationMs = max(attrInt(attrs, "duration_ms"), 0)
		uncachedSemantic = true

	default:
		// Drop noisy runtime / debug logs (e.g. startup_phase, credential fallback, flushing metrics).
		return nil, false, false, false
	}

	ev.EventID = buildOtelEventID(attrs, ev)
	ev.Attributes = marshalSanitizedOtelAttrs(attrs, resAttrs)
	return ev, uncachedSemantic, isBackfill, true
}

func buildOtelEventID(attrs map[string]any, ev *model.OtelTelemetryEvent) string {
	explicit := firstNonEmpty(attrString(attrs, "ai.event.id"), attrString(attrs, "event.id"))
	if explicit != "" {
		if !strings.HasPrefix(explicit, "ext-") {
			explicit = "ext-" + explicit
		}
		if len(explicit) > 64 {
			explicit = explicit[:64]
		}
		return explicit
	}
	step := firstNonEmpty(attrString(attrs, "antigravity.step_index"), attrString(attrs, "step_index"))
	raw := fmt.Sprintf("%s|%d|%s|%s|%d|%s|%d|%d|%d|%s|%s",
		ev.Source,
		ev.UserID,
		ev.SessionID,
		ev.EventType,
		ev.OccurredAt.UnixMilli(),
		ev.BaseModel,
		ev.PromptTokens,
		ev.CompletionTokens,
		ev.CacheReadTokens,
		ev.ToolName,
		step,
	)
	sum := sha256.Sum256([]byte(raw))
	return "ext-otel:" + hex.EncodeToString(sum[:12])
}

func marshalSanitizedOtelAttrs(attrs, resAttrs map[string]any) string {
	safe := map[string]any{}
	for k, v := range attrs {
		if isSensitiveOtelAttrKey(k) {
			continue
		}
		safe[k] = v
	}
	for _, rk := range []string{"service.name", "service.version", "env"} {
		if v, ok := resAttrs[rk]; ok {
			safe["resource."+rk] = v
		}
	}
	b, err := json.Marshal(safe)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func isSensitiveOtelAttrKey(key string) bool {
	lk := strings.ToLower(strings.TrimSpace(key))
	if lk == "prompt_length" || strings.HasSuffix(lk, "_token_count") || strings.HasSuffix(lk, "_tokens") || lk == "token_id" || lk == "token_name" {
		return false
	}
	for _, banned := range []string{"prompt", "content", "thinking", "messages", "body", "authorization", "api_key", "secret", "password", "cookie", "tool_args", "arguments"} {
		if strings.Contains(lk, banned) {
			return true
		}
	}
	return false
}

func parseOtelTimestamp(attrs map[string]any, lr OtlpLogRecord) time.Time {
	if ts := attrString(attrs, "event.timestamp"); ts != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			return parsed.UTC()
		}
	}
	if ns := parseNanoInt64(lr.ObservedTimeUnixNano); ns > 0 {
		return time.Unix(0, ns).UTC()
	}
	if ns := parseNanoInt64(lr.TimeUnixNano); ns > 0 {
		return time.Unix(0, ns).UTC()
	}
	return time.Now().UTC()
}

func parseNanoInt64(v any) int64 {
	switch x := v.(type) {
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case float64:
		return int64(x)
	case int64:
		return x
	case json.Number:
		n, _ := x.Int64()
		return n
	default:
		return 0
	}
}

func otlpAttrsToMap(kvs []OtlpKeyValue) map[string]any {
	m := make(map[string]any, len(kvs))
	for _, kv := range kvs {
		if kv.Key == "" {
			continue
		}
		if kv.Value.StringValue != nil {
			m[kv.Key] = *kv.Value.StringValue
		} else if kv.Value.BoolValue != nil {
			m[kv.Key] = *kv.Value.BoolValue
		} else if kv.Value.IntValue != nil {
			m[kv.Key] = kv.Value.IntValue
		} else if kv.Value.DoubleValue != nil {
			m[kv.Key] = kv.Value.DoubleValue
		}
	}
	return m
}

func attrString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		return strconv.FormatBool(x)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func attrInt(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func firstPositiveInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return attrInt(m, k)
		}
	}
	return 0
}

func attrBool(m map[string]any, key string) (bool, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return false, false
	}
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(x))
		if err == nil {
			return b, true
		}
	}
	return false, false
}

func attrBoolOr(m map[string]any, key string, fallback bool) bool {
	if b, ok := attrBool(m, key); ok {
		return b
	}
	return fallback
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
