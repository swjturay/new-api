package router

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupOtelTestEnv(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevRedis := common.RedisEnabled
	prevDataExport := common.DataExportEnabled
	prevLogConsume := common.LogConsumeEnabled
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()

	model.DB, model.LOG_DB = db, db
	common.RedisEnabled = false
	common.DataExportEnabled = true
	common.LogConsumeEnabled = true
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitCommonColumnsForTest()
	model.ResetExternalOtelChannelCache()

	t.Cleanup(func() {
		model.SaveQuotaDataCache()
		model.ResetExternalOtelChannelCache()
		assert.NoError(t, pool.Close())
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.RedisEnabled = prevRedis
		common.DataExportEnabled = prevDataExport
		common.LogConsumeEnabled = prevLogConsume
		common.SetDatabaseTypes(prevMainType, prevLogType)
		model.InitCommonColumnsForTest()
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Token{},
		&model.Channel{},
		&model.Log{},
		&model.QuotaData{},
		&model.OtelTelemetryEvent{},
	))

	engine := gin.New()
	SetApiRouter(engine)
	return engine, db
}

func TestOtelInternalAuthAndResolveToken(t *testing.T) {
	engine, db := setupOtelTestEnv(t)

	// 1. Fails closed when OTEL_INTERNAL_TOKEN is unset.
	t.Setenv("OTEL_INTERNAL_TOKEN", "")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/internal/otel/resolve-token", nil)
	engine.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	// 2. Rejects missing/wrong internal token.
	t.Setenv("OTEL_INTERNAL_TOKEN", "test-internal-secret")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/internal/otel/resolve-token", nil)
	req.Header.Set("X-Otel-Internal-Token", "wrong-secret")
	engine.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 3. Resolves a valid sk-... user token with authoritative user & group.
	user := model.User{
		Username: "wangzhurui",
		AffCode:  "wzr1",
		Group:    "解决方案开发与验证部013组",
		Status:   common.UserStatusEnabled,
		Quota:    100000,
	}
	require.NoError(t, db.Create(&user).Error)
	tok := model.Token{
		UserId:         user.Id,
		Key:            "abc123validkey",
		Name:           "codex-key",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		UnlimitedQuota: true,
		RemainQuota:    50000,
	}
	require.NoError(t, db.Create(&tok).Error)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/internal/otel/resolve-token", nil)
	req.Header.Set("X-Otel-Internal-Token", "test-internal-secret")
	req.Header.Set("X-Client-Token", "Bearer sk-abc123validkey-extra")
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success bool                     `json:"success"`
		Data    service.OtelUserIdentity `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.Equal(t, user.Id, resp.Data.UserID)
	assert.Equal(t, "wangzhurui", resp.Data.Username)
	assert.Equal(t, "解决方案开发与验证部013组", resp.Data.UserGroup)
	assert.Equal(t, tok.Id, resp.Data.TokenID)
	assert.Equal(t, "codex-key", resp.Data.TokenName)
}

func TestOtelIngestCodexAntiDoubleCountAndBYOADisplayQuota(t *testing.T) {
	engine, db := setupOtelTestEnv(t)
	t.Setenv("OTEL_INTERNAL_TOKEN", "test-internal-secret")

	// Seed a known model ratio for display quota verification.
	prevRatios := ratio_setting.GetModelRatioCopy()
	prevComp := ratio_setting.GetCompletionRatioCopy()
	prevCache := ratio_setting.GetCacheRatioCopy()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(mustJSON(t, prevRatios)))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(mustJSON(t, prevComp)))
		require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(mustJSON(t, prevCache)))
	})
	testRatios := ratio_setting.GetModelRatioCopy()
	testRatios["gpt-6.3-astra"] = 2.0
	testComp := ratio_setting.GetCompletionRatioCopy()
	testComp["gpt-6.3-astra"] = 4.0
	testCache := ratio_setting.GetCacheRatioCopy()
	testCache["gpt-6.3-astra"] = 0.25
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(mustJSON(t, testRatios)))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(mustJSON(t, testComp)))
	require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(mustJSON(t, testCache)))

	user := model.User{
		Username: "wangzhurui",
		AffCode:  "wzr2",
		Group:    "解决方案开发与验证部013组",
		Status:   common.UserStatusEnabled,
		Quota:    100000,
	}
	require.NoError(t, db.Create(&user).Error)
	tok := model.Token{
		UserId:         user.Id,
		Key:            "tok2",
		Name:           "codex-key",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		UnlimitedQuota: false,
		RemainQuota:    50000,
	}
	require.NoError(t, db.Create(&tok).Error)

	// Pre-record a real gateway consume log at 2026-12-14T12:22:03Z (13202 / 5)
	// matching the captured Codex magpie-proxied turn.
	gwTs := time.Date(2026, 12, 14, 12, 22, 3, 0, time.UTC).Unix()
	require.NoError(t, db.Create(&model.Log{
		UserId:           user.Id,
		Username:         user.Username,
		CreatedAt:        gwTs,
		Type:             model.LogTypeConsume,
		ModelName:        "gpt-6.3-astra",
		PromptTokens:     13202,
		CompletionTokens: 5,
		Quota:            52848,
		ChannelId:        60,
		TokenId:          tok.Id,
		Group:            user.Group,
		RequestId:        "20261214122144-gw-real",
	}).Error)

	// Send one Codex OTLP batch containing:
	// - noisy delta event (dropped)
	// - first response.completed without token fields (dropped)
	// - second response.completed matching the gateway turn 13202/5 (routed_via=gateway, NOT double-counted in logs!)
	// - a genuine BYOA Codex turn 2000 input (1000 cached) / 100 output (routed_via=byoa, recorded with display Quota, ZERO balance deduction!)
	// - codex.conversation_starts (stored in otel_telemetry_events only)
	batch := map[string]any{
		"resourceLogs": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []any{
						kvStr("service.name", "codex_exec"),
						kvInt("ai.user.id", user.Id),
						kvStr("ai.user.name", user.Username),
						kvStr("ai.user.group", user.Group),
						kvInt("ai.token.id", tok.Id),
						kvStr("ai.token.name", tok.Name),
					},
				},
				"scopeLogs": []any{
					map[string]any{
						"logRecords": []any{
							// Noise delta -> dropped
							map[string]any{
								"timeUnixNano": "0",
								"attributes": []any{
									kvStr("event.name", "codex.sse_event"),
									kvStr("event.kind", "response.output_text.delta"),
									kvStr("event.timestamp", "2026-12-14T12:22:02.100Z"),
								},
							},
							// Tokenless response.completed -> dropped
							map[string]any{
								"timeUnixNano": "0",
								"attributes": []any{
									kvStr("event.name", "codex.sse_event"),
									kvStr("event.kind", "response.completed"),
									kvStr("duration_ms", "15000"),
									kvStr("event.timestamp", "2026-12-14T12:22:03.100Z"),
								},
							},
							// Gateway-proxied turn (13202 / 5) -> matched against gateway log, skipped from logs/quota_data!
							map[string]any{
								"timeUnixNano": "0",
								"attributes": []any{
									kvStr("event.name", "codex.sse_event"),
									kvStr("event.kind", "response.completed"),
									kvStr("input_token_count", "13202"),
									kvStr("output_token_count", "5"),
									kvStr("cached_token_count", "0"),
									kvStr("tool_token_count", "13207"),
									kvStr("ttft_ms", "15958"),
									kvStr("model", "aigw/gpt-6.3-astra"),
									kvStr("conversation.id", "conv-gw-1"),
									kvStr("event.timestamp", "2026-12-14T12:22:03.110Z"),
									kvStr("prompt", "SHOULD_BE_STRIPPED"),
								},
							},
							// Genuine BYOA turn (2000 input incl 1000 cached, 100 output) -> recorded!
							// Expected display Quota: (1000*1 + 1000*0.25 + 100*4) * 2.0 = (1250 + 400)*2 = 3300
							map[string]any{
								"timeUnixNano": "0",
								"attributes": []any{
									kvStr("event.name", "codex.sse_event"),
									kvStr("event.kind", "response.completed"),
									kvStr("input_token_count", "2000"),
									kvStr("output_token_count", "100"),
									kvStr("cached_token_count", "1000"),
									kvStr("tool_token_count", "2100"),
									kvStr("ttft_ms", "2100"),
									kvStr("model", "gpt-6.3-astra"),
									kvStr("model_reasoning_effort", "high"),
									kvStr("conversation.id", "conv-byoa-1"),
									kvStr("event.timestamp", "2026-12-14T12:25:10.000Z"),
								},
							},
							// Conversation start lifecycle event -> stored in otel_telemetry_events only
							map[string]any{
								"timeUnixNano": "0",
								"attributes": []any{
									kvStr("event.name", "codex.conversation_starts"),
									kvStr("model", "gpt-6.3-astra"),
									kvStr("conversation.id", "conv-byoa-1"),
									kvStr("event.timestamp", "2026-12-14T12:25:00.000Z"),
								},
							},
						},
					},
				},
			},
		},
	}

	summary := postOtelIngest(t, engine, batch, false)
	assert.Equal(t, 5, summary.Received)
	assert.Equal(t, 2, summary.DroppedNoise)
	assert.Equal(t, 3, summary.Inserted)
	assert.Equal(t, 1, summary.GatewaySkipped)
	assert.Equal(t, 1, summary.BYOARecorded)
	assert.Equal(t, 0, summary.Errors)

	// Verify logs table: 1 original gateway row + 1 BYOA row (NOT 2 gateway rows!).
	var logs []model.Log
	require.NoError(t, db.Order("id asc").Find(&logs).Error)
	require.Len(t, logs, 2)
	byoaLog := logs[1]
	assert.Equal(t, "gpt-6.3-astra", byoaLog.ModelName)
	assert.Equal(t, 2000, byoaLog.PromptTokens)
	assert.Equal(t, 100, byoaLog.CompletionTokens)
	assert.Equal(t, 3300, byoaLog.Quota)
	assert.Contains(t, byoaLog.Other, `"external_byoa":true`)
	assert.Contains(t, byoaLog.Other, `"billing_deducted":false`)

	// Verify virtual channel is manually disabled (never routed).
	var vch model.Channel
	require.NoError(t, db.First(&vch, byoaLog.ChannelId).Error)
	assert.Equal(t, "external-codex-byoa", vch.Name)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, vch.Status)

	// Verify ZERO balance deduction on user and token.
	var userAfter model.User
	var tokAfter model.Token
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	require.NoError(t, db.First(&tokAfter, tok.Id).Error)
	assert.Equal(t, 100000, userAfter.Quota)
	assert.Equal(t, 50000, tokAfter.RemainQuota)

	// Verify sensitive "prompt" attribute was stripped in otel_telemetry_events.
	var gwEv model.OtelTelemetryEvent
	require.NoError(t, db.Where("session_id = ? AND event_type = ?", "conv-gw-1", model.OtelEventTypeLLMRequest).First(&gwEv).Error)
	assert.Equal(t, model.OtelRoutedViaGateway, gwEv.RoutedVia)
	assert.NotContains(t, gwEv.Attributes, "SHOULD_BE_STRIPPED")

	// Verify QuotaData cache flushes cleanly with cache_read_tokens.
	model.SaveQuotaDataCache()
	var qd model.QuotaData
	require.NoError(t, db.Where("channel_id = ?", vch.Id).First(&qd).Error)
	assert.Equal(t, 1, qd.Count)
	assert.Equal(t, 2100, qd.TokenUsed)
	assert.Equal(t, int64(1000), qd.CacheReadTokens)
	assert.Equal(t, 3300, qd.Quota)
}

func TestOtelIngestAntigravityIdempotencyAndGzip(t *testing.T) {
	engine, db := setupOtelTestEnv(t)
	t.Setenv("OTEL_INTERNAL_TOKEN", "test-internal-secret")

	user := model.User{
		Username: "alice",
		AffCode:  "alice1",
		Group:    "智慧媒体开发部",
		Status:   common.UserStatusEnabled,
		Quota:    20000,
	}
	require.NoError(t, db.Create(&user).Error)

	batch := map[string]any{
		"resourceLogs": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []any{
						kvStr("service.name", "antigravity"),
						kvStr("ai.source", "antigravity"),
						kvInt("ai.user.id", user.Id),
						kvStr("ai.user.name", user.Username),
						kvStr("ai.user.group", user.Group),
						kvInt("ai.token.id", 7),
						kvStr("ai.token.name", "agy-key"),
					},
				},
				"scopeLogs": []any{
					map[string]any{
						"logRecords": []any{
							map[string]any{
								"attributes": []any{
									kvStr("event.name", "antigravity.planner_response"),
									kvStr("ai.event.id", "ext-agy:conv1-step42"),
									kvStr("conversation.id", "conv-agy-1"),
									kvStr("antigravity.step_index", "42"),
									kvStr("gen_ai.request.model", "gemini-4-neon-unconfigured-test"),
									kvInt("gen_ai.usage.input_tokens", 4366),
									kvInt("gen_ai.usage.cache_read.input_tokens", 505788),
									kvInt("gen_ai.usage.output_tokens", 1465),
									kvStr("event.timestamp", "2026-12-14T12:30:00Z"),
								},
							},
						},
					},
				},
			},
		},
	}

	s1 := postOtelIngest(t, engine, batch, false)
	assert.Equal(t, 1, s1.Inserted)
	assert.Equal(t, 1, s1.BYOARecorded)
	assert.Equal(t, 0, s1.Deduplicated)

	var agyLog model.Log
	require.NoError(t, db.Where("request_id = ?", "ext-agy:conv1-step42").First(&agyLog).Error)
	assert.Equal(t, 4366+505788, agyLog.PromptTokens)
	assert.Equal(t, 1465, agyLog.CompletionTokens)
	assert.Equal(t, 0, agyLog.Quota)
	assert.Contains(t, agyLog.Other, `"pricing_unconfigured":true`)

	// Replay identical payload with gzip encoding -> 100% deduplicated, 0 new logs.
	s2 := postOtelIngest(t, engine, batch, true)
	assert.Equal(t, 0, s2.Inserted)
	assert.Equal(t, 1, s2.Deduplicated)
	assert.Equal(t, 0, s2.BYOARecorded)

	var logCount int64
	require.NoError(t, db.Model(&model.Log{}).Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)
}

func TestOtelBackfillDeduplicatesAgainstLiveCodexAndHistoricalGateway(t *testing.T) {
	engine, db := setupOtelTestEnv(t)
	t.Setenv("OTEL_INTERNAL_TOKEN", "test-internal-secret")

	user := model.User{
		Username: "bob",
		AffCode:  "bob1",
		Group:    "解决方案开发与验证部004组",
		Status:   common.UserStatusEnabled,
		Quota:    30000,
	}
	require.NoError(t, db.Create(&user).Error)

	// 1. Seed a real gateway consume log from 16 days ago (well outside Redis 10m TTL).
	histGwTs := time.Date(2026, 11, 29, 8, 15, 10, 0, time.UTC)
	require.NoError(t, db.Create(&model.Log{
		UserId:           user.Id,
		Username:         user.Username,
		CreatedAt:        histGwTs.Unix(),
		Type:             model.LogTypeConsume,
		ModelName:        "gpt-6.3-astra",
		PromptTokens:     5000,
		CompletionTokens: 200,
		Quota:            1234,
		ChannelId:        60,
		TokenId:          9,
		Group:            user.Group,
		RequestId:        "20261129-gw-hist-1",
	}).Error)

	// 2. First ingest a LIVE Codex OTLP turn at 2026-12-01T10:00:00.120Z (gets ext-otel:<hash>).
	liveBatch := map[string]any{
		"resourceLogs": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []any{
						kvStr("service.name", "codex_exec"),
						kvInt("ai.user.id", user.Id),
						kvStr("ai.user.name", user.Username),
						kvStr("ai.user.group", user.Group),
						kvInt("ai.token.id", 9),
						kvStr("ai.token.name", "codex-key"),
					},
				},
				"scopeLogs": []any{
					map[string]any{
						"logRecords": []any{
							map[string]any{
								"attributes": []any{
									kvStr("event.name", "codex.sse_event"),
									kvStr("event.kind", "response.completed"),
									kvStr("input_token_count", "8000"),
									kvStr("output_token_count", "300"),
									kvStr("cached_token_count", "4000"),
									kvStr("model", "gpt-6.3-astra"),
									kvStr("conversation.id", "sess-overlap-1"),
									kvStr("event.timestamp", "2026-12-01T10:00:00.120Z"),
								},
							},
						},
					},
				},
			},
		},
	}
	sLive := postOtelIngest(t, engine, liveBatch, false)
	assert.Equal(t, 1, sLive.Inserted)
	assert.Equal(t, 1, sLive.BYOARecorded)

	// 3. Now send a Codex BACKFILL batch containing:
	//    a) The SAME turn as liveBatch with a 330ms later rollout timestamp & distinct ext-cdx event ID -> MUST deduplicate!
	//    b) The 16-day-old gateway turn -> MUST be caught by DB gateway fallback (GatewaySkipped=1, BYOARecorded=0)!
	//    c) A genuine 16-day-old BYOA turn -> MUST record with historical CreatedAt & historical QuotaData hour bucket!
	histByoaTs := time.Date(2026, 11, 29, 9, 42, 15, 0, time.UTC)
	backfillBatch := map[string]any{
		"resourceLogs": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []any{
						kvStr("service.name", "codex_cli"),
						kvStr("ai.source", "codex_byoa"),
						kvBool("ai.backfill", true),
						kvInt("ai.user.id", user.Id),
						kvStr("ai.user.name", user.Username),
						kvStr("ai.user.group", user.Group),
						kvInt("ai.token.id", 9),
						kvStr("ai.token.name", "codex-key"),
					},
				},
				"scopeLogs": []any{
					map[string]any{
						"logRecords": []any{
							// a) Overlapping live turn with different ms timestamp & explicit ext-cdx ID
							map[string]any{
								"attributes": []any{
									kvStr("event.name", "codex.sse_event"),
									kvStr("event.kind", "response.completed"),
									kvStr("ai.event.id", "ext-cdx:resp_overlap_001"),
									kvStr("input_token_count", "8000"),
									kvStr("output_token_count", "300"),
									kvStr("cached_token_count", "4000"),
									kvStr("model", "gpt-6.3-astra"),
									kvStr("conversation.id", "sess-overlap-1"),
									kvStr("event.timestamp", "2026-12-01T10:00:00.450Z"),
								},
							},
							// b) Historical gateway turn from 16 days ago
							map[string]any{
								"attributes": []any{
									kvStr("event.name", "codex.sse_event"),
									kvStr("event.kind", "response.completed"),
									kvStr("ai.event.id", "ext-cdx:resp_hist_gw_001"),
									kvStr("input_token_count", "5000"),
									kvStr("output_token_count", "200"),
									kvStr("model", "aigw/gpt-6.3-astra"),
									kvStr("conversation.id", "sess-gw-old"),
									kvStr("event.timestamp", histGwTs.Add(2*time.Second).Format(time.RFC3339Nano)),
								},
							},
							// c) Genuine historical BYOA turn from 16 days ago
							map[string]any{
								"attributes": []any{
									kvStr("event.name", "codex.sse_event"),
									kvStr("event.kind", "response.completed"),
									kvStr("ai.event.id", "ext-cdx:resp_hist_byoa_001"),
									kvStr("input_token_count", "3200"),
									kvStr("output_token_count", "150"),
									kvStr("cached_token_count", "1000"),
									kvStr("model", "gpt-6.3-astra"),
									kvStr("conversation.id", "sess-byoa-old"),
									kvStr("event.timestamp", histByoaTs.Format(time.RFC3339Nano)),
								},
							},
						},
					},
				},
			},
		},
	}

	sBf := postOtelIngest(t, engine, backfillBatch, false)
	assert.Equal(t, 3, sBf.Received)
	assert.Equal(t, 1, sBf.Deduplicated)
	assert.Equal(t, 2, sBf.Inserted)
	assert.Equal(t, 1, sBf.GatewaySkipped)
	assert.Equal(t, 1, sBf.BYOARecorded)
	assert.Equal(t, 0, sBf.Errors)

	// Verify logs table has 3 total rows: 1 original gateway + 1 live BYOA + 1 historical BYOA.
	var logs []model.Log
	require.NoError(t, db.Order("id asc").Find(&logs).Error)
	require.Len(t, logs, 3)
	assert.Equal(t, histByoaTs.Unix(), logs[2].CreatedAt)
	assert.Equal(t, "ext-cdx:resp_hist_byoa_001", logs[2].RequestId)

	// Verify historical QuotaData lands in exact historical hour bucket (09:00:00Z).
	model.SaveQuotaDataCache()
	expectedBucket := histByoaTs.Unix() - (histByoaTs.Unix() % 3600)
	var qd model.QuotaData
	require.NoError(t, db.Where("user_id = ? AND created_at = ?", user.Id, expectedBucket).First(&qd).Error)
	assert.Equal(t, 1, qd.Count)
	assert.Equal(t, 3350, qd.TokenUsed)
}

func TestOtelAntigravityModelAndEffortNormalization(t *testing.T) {
	cases := []struct {
		raw        string
		wantBase   string
		wantEffort string
	}{
		{"gemini-4-hydrogen-high", "gemini-4-hydrogen", "high"},
		{"gemini-4-hydrogen-tiered-high", "gemini-4-hydrogen", "high"},
		{"gemini-4-hydrogen-tiered", "gemini-4-hydrogen", ""},
		{"gemini-4-neon-medium", "gemini-4-neon", "medium"},
		{"gemini-4-carbon-high", "gemini-4-carbon", "high"},
		{"gemini-4-argon-medium", "gemini-4-argon", "medium"},
		{"claude-opus-5-5-high", "claude-opus-5-5", "high"},
		{"claude-opus-4-6-thinking", "claude-opus-4-6", "thinking"},
		{"gemini-3.8-flash-low", "gemini-3.8-flash", "low"},
		{"aigw/gemini-4-neon-high", "gemini-4-neon", "high"},
		{"gpt-4o-mini", "gpt-4o-mini", ""},
		{"o3-mini", "o3-mini", ""},
		{"gpt-6.3-astra", "gpt-6.3-astra", ""},
		{"claude-sonnet-4-6", "claude-sonnet-4-6", ""},
		{"deepseek-v4.1-flash-1214", "deepseek-v4.1-flash-1214", ""},
	}
	for _, tc := range cases {
		gotBase, gotEffort := model.SplitOtelModelAndEffort(tc.raw)
		assert.Equal(t, tc.wantBase, gotBase, "raw=%s", tc.raw)
		assert.Equal(t, tc.wantEffort, gotEffort, "raw=%s", tc.raw)
	}

	engine, db := setupOtelTestEnv(t)
	t.Setenv("OTEL_INTERNAL_TOKEN", "test-internal-secret")

	prevRatios := ratio_setting.GetModelRatioCopy()
	prevComp := ratio_setting.GetCompletionRatioCopy()
	prevCache := ratio_setting.GetCacheRatioCopy()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(mustJSON(t, prevRatios)))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(mustJSON(t, prevComp)))
		require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(mustJSON(t, prevCache)))
	})
	testRatios := ratio_setting.GetModelRatioCopy()
	testRatios["gemini-4-hydrogen"] = 1.0
	testComp := ratio_setting.GetCompletionRatioCopy()
	testComp["gemini-4-hydrogen"] = 5.0
	testCache := ratio_setting.GetCacheRatioCopy()
	testCache["gemini-4-hydrogen"] = 0.05
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(mustJSON(t, testRatios)))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(mustJSON(t, testComp)))
	require.NoError(t, ratio_setting.UpdateCacheRatioByJSONString(mustJSON(t, testCache)))

	user := model.User{
		Username: "normuser",
		AffCode:  "norm1",
		Group:    "解决方案开发与验证部001组",
		Status:   common.UserStatusEnabled,
		Quota:    10000,
	}
	require.NoError(t, db.Create(&user).Error)

	batch := map[string]any{
		"resourceLogs": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []any{
						kvStr("service.name", "antigravity"),
						kvStr("ai.source", "antigravity"),
						kvInt("ai.user.id", user.Id),
						kvStr("ai.user.name", user.Username),
						kvStr("ai.user.group", user.Group),
						kvInt("ai.token.id", 11),
						kvStr("ai.token.name", "agy-norm"),
					},
				},
				"scopeLogs": []any{
					map[string]any{
						"logRecords": []any{
							map[string]any{
								"attributes": []any{
									kvStr("event.name", "antigravity.planner_response"),
									kvStr("ai.event.id", "ext-agy:norm-tiered-1"),
									kvStr("conversation.id", "conv-norm-1"),
									kvStr("gen_ai.request.model", "gemini-4-hydrogen-tiered-high"),
									kvInt("gen_ai.usage.input_tokens", 1000),
									kvInt("gen_ai.usage.cache_read.input_tokens", 20000),
									kvInt("gen_ai.usage.output_tokens", 200),
									kvStr("event.timestamp", "2026-12-15T10:00:00Z"),
								},
							},
						},
					},
				},
			},
		},
	}

	s := postOtelIngest(t, engine, batch, false)
	assert.Equal(t, 1, s.Inserted)
	assert.Equal(t, 1, s.BYOARecorded)

	var ev model.OtelTelemetryEvent
	require.NoError(t, db.Where("event_id = ?", "ext-agy:norm-tiered-1").First(&ev).Error)
	assert.Equal(t, "gemini-4-hydrogen-tiered-high", ev.Model)
	assert.Equal(t, "gemini-4-hydrogen", ev.BaseModel)
	assert.Equal(t, "high", ev.ReasoningEffort)
	// (1000*1 + 20000*0.05 + 200*5) * 1.0 = (1000 + 1000 + 1000) = 3000
	assert.Equal(t, 3000, ev.DisplayQuota)

	var logRow model.Log
	require.NoError(t, db.Where("request_id = ?", "ext-agy:norm-tiered-1").First(&logRow).Error)
	assert.Equal(t, "gemini-4-hydrogen", logRow.ModelName)
	assert.Equal(t, 3000, logRow.Quota)
	assert.Contains(t, logRow.Other, `"reasoning_effort":"high"`)
}

func postOtelIngest(t *testing.T, engine *gin.Engine, payload any, useGzip bool) service.OtelIngestSummary {
	t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(t, err)

	var body bytes.Buffer
	if useGzip {
		gz := gzip.NewWriter(&body)
		_, err = gz.Write(raw)
		require.NoError(t, err)
		require.NoError(t, gz.Close())
	} else {
		body.Write(raw)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/internal/otel/ingest", &body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Otel-Internal-Token", "test-internal-secret")
	if useGzip {
		req.Header.Set("Content-Encoding", "gzip")
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp struct {
		Success bool                      `json:"success"`
		Data    service.OtelIngestSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	return resp.Data
}

func kvStr(k, v string) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"stringValue": v}}
}

func kvInt(k string, v int) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"intValue": v}}
}

func kvBool(k string, v bool) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"boolValue": v}}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return strings.TrimSpace(string(b))
}
