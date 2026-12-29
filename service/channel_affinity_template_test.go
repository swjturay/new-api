package service

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cachex"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/samber/hot"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildChannelAffinityTemplateContextForTest(meta channelAffinityMeta) *gin.Context {
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	setChannelAffinityContext(ctx, meta)
	return ctx
}

func TestApplyChannelAffinityOverrideTemplate_NoTemplate(t *testing.T) {
	ctx := buildChannelAffinityTemplateContextForTest(channelAffinityMeta{
		RuleName: "rule-no-template",
	})
	base := map[string]any{
		"temperature": 0.7,
	}

	merged, applied := ApplyChannelAffinityOverrideTemplate(ctx, base)
	require.False(t, applied)
	require.Equal(t, base, merged)
}

func TestApplyChannelAffinityOverrideTemplate_MergeTemplate(t *testing.T) {
	ctx := buildChannelAffinityTemplateContextForTest(channelAffinityMeta{
		RuleName: "rule-with-template",
		ParamTemplate: map[string]any{
			"temperature": 0.2,
			"top_p":       0.95,
		},
		UsingGroup:     "default",
		ModelName:      "gpt-4.1",
		RequestPath:    "/v1/responses",
		KeySourceType:  "gjson",
		KeySourcePath:  "prompt_cache_key",
		KeyHint:        "abcd...wxyz",
		KeyFingerprint: "abcd1234",
	})
	base := map[string]any{
		"temperature": 0.7,
		"max_tokens":  2000,
	}

	merged, applied := ApplyChannelAffinityOverrideTemplate(ctx, base)
	require.True(t, applied)
	require.Equal(t, 0.7, merged["temperature"])
	require.Equal(t, 0.95, merged["top_p"])
	require.Equal(t, 2000, merged["max_tokens"])
	require.Equal(t, 0.7, base["temperature"])

	anyInfo, ok := ctx.Get(ginKeyChannelAffinityLogInfo)
	require.True(t, ok)
	info, ok := anyInfo.(map[string]any)
	require.True(t, ok)
	overrideInfoAny, ok := info["override_template"]
	require.True(t, ok)
	overrideInfo, ok := overrideInfoAny.(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, overrideInfo["applied"])
	require.Equal(t, "rule-with-template", overrideInfo["rule_name"])
	require.EqualValues(t, 2, overrideInfo["param_override_keys"])
}

func TestApplyChannelAffinityOverrideTemplate_MergeOperations(t *testing.T) {
	ctx := buildChannelAffinityTemplateContextForTest(channelAffinityMeta{
		RuleName: "rule-with-ops-template",
		ParamTemplate: map[string]any{
			"operations": []map[string]any{
				{
					"mode":  "pass_headers",
					"value": []string{"Originator"},
				},
			},
		},
	})
	base := map[string]any{
		"temperature": 0.7,
		"operations": []map[string]any{
			{
				"path":  "model",
				"mode":  "trim_prefix",
				"value": "openai/",
			},
		},
	}

	merged, applied := ApplyChannelAffinityOverrideTemplate(ctx, base)
	require.True(t, applied)
	require.Equal(t, 0.7, merged["temperature"])

	opsAny, ok := merged["operations"]
	require.True(t, ok)
	ops, ok := opsAny.([]any)
	require.True(t, ok)
	require.Len(t, ops, 2)

	firstOp, ok := ops[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "pass_headers", firstOp["mode"])

	secondOp, ok := ops[1].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "trim_prefix", secondOp["mode"])
}

func TestShouldSkipRetryAfterChannelAffinityFailure(t *testing.T) {
	tests := []struct {
		name string
		ctx  func() *gin.Context
		want bool
	}{
		{
			name: "nil context",
			ctx: func() *gin.Context {
				return nil
			},
			want: false,
		},
		{
			name: "explicit skip retry flag in context",
			ctx: func() *gin.Context {
				ctx := buildChannelAffinityTemplateContextForTest(channelAffinityMeta{
					RuleName:   "rule-explicit-flag",
					SkipRetry:  false,
					UsingGroup: "default",
					ModelName:  "gpt-5",
				})
				ctx.Set(ginKeyChannelAffinitySkipRetry, true)
				return ctx
			},
			want: true,
		},
		{
			name: "fallback to matched rule meta",
			ctx: func() *gin.Context {
				return buildChannelAffinityTemplateContextForTest(channelAffinityMeta{
					RuleName:   "rule-skip-retry",
					SkipRetry:  true,
					UsingGroup: "default",
					ModelName:  "gpt-5",
				})
			},
			want: true,
		},
		{
			name: "no flag and no skip retry meta",
			ctx: func() *gin.Context {
				return buildChannelAffinityTemplateContextForTest(channelAffinityMeta{
					RuleName:   "rule-no-skip-retry",
					SkipRetry:  false,
					UsingGroup: "default",
					ModelName:  "gpt-5",
				})
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, ShouldSkipRetryAfterChannelAffinityFailure(tt.ctx()))
		})
	}
}

func TestExtractChannelAffinityValue_RequestHeader(t *testing.T) {
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("X-Affinity-Key", " tenant-123 ")

	value := extractChannelAffinityValue(ctx, operation_setting.ChannelAffinityKeySource{
		Type: "request_header",
		Key:  "X-Affinity-Key",
	})

	require.Equal(t, "tenant-123", value)
}

func TestExtractChannelAffinityValue_JSONFile(t *testing.T) {
	previous := common.GetDiskCacheConfig()
	common.SetDiskCacheConfig(common.DiskCacheConfig{Enabled: true, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
	t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"image":"`+strings.Repeat("A", 1<<20)+`","metadata":{"key":" tenant-123 ","count":0,"enabled":false},"items":[{"id":"chosen"}]}`))
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	for _, tc := range []struct{ path, want string }{
		{"metadata.key", "tenant-123"},
		{"metadata.count", "0"},
		{"metadata.enabled", "false"},
		{"items.0.id", "chosen"},
		{`items.#(id=="chosen").id`, "chosen"},
		{"absent", ""},
	} {
		assert.Equal(t, tc.want, extractChannelAffinityValue(c, operation_setting.ChannelAffinityKeySource{Type: "gjson", Path: tc.path}), tc.path)
	}
}

func TestGetPreferredChannelByAffinity_RequestHeaderKeySource(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rule := operation_setting.ChannelAffinityRule{
		Name:       "header-affinity",
		ModelRegex: []string{"^gpt-.*$"},
		PathRegex:  []string{"/v1/responses"},
		KeySources: []operation_setting.ChannelAffinityKeySource{
			{Type: "request_header", Key: "X-Affinity-Key"},
		},
		IncludeRuleName:  true,
		IncludeModelName: true,
	}

	affinityValue := fmt.Sprintf("header-hit-%d", time.Now().UnixNano())
	cacheKeySuffix := buildChannelAffinityCacheKeySuffix(rule, "gpt-5", "default", affinityValue)

	cache := getChannelAffinityCache()
	require.NoError(t, cache.SetWithTTL(cacheKeySuffix, 9528, time.Minute))
	t.Cleanup(func() {
		_, _ = cache.DeleteMany([]string{cacheKeySuffix})
	})

	setting := operation_setting.GetChannelAffinitySetting()
	originalRules := setting.Rules
	setting.Rules = append([]operation_setting.ChannelAffinityRule{rule}, originalRules...)
	t.Cleanup(func() {
		setting.Rules = originalRules
	})

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("X-Affinity-Key", affinityValue)

	channelID, found := GetPreferredChannelByAffinity(ctx, "gpt-5", "default")
	require.True(t, found)
	require.Equal(t, 9528, channelID)

	meta, ok := getChannelAffinityMeta(ctx)
	require.True(t, ok)
	require.Equal(t, "request_header", meta.KeySourceType)
	require.Equal(t, "X-Affinity-Key", meta.KeySourceKey)
	require.Equal(t, buildChannelAffinityKeyHint(affinityValue), meta.KeyHint)
}

func TestClearCurrentChannelAffinityCache(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cacheKeySuffix := fmt.Sprintf("codex cli trace:default:clear-current-%d", time.Now().UnixNano())
	cacheKeyFull := channelAffinityCacheNamespace + ":" + cacheKeySuffix
	cache := getChannelAffinityCache()
	require.NoError(t, cache.SetWithTTL(cacheKeySuffix, 9527, time.Minute))
	t.Cleanup(func() {
		_, _ = cache.DeleteMany([]string{cacheKeySuffix})
	})

	ctx := buildChannelAffinityTemplateContextForTest(channelAffinityMeta{
		CacheKey:   cacheKeyFull,
		TTLSeconds: 60,
		RuleName:   "codex cli trace",
		SkipRetry:  true,
	})
	require.True(t, ShouldSkipRetryAfterChannelAffinityFailure(ctx))

	deleted := ClearCurrentChannelAffinityCache(ctx)
	require.True(t, deleted)
	_, found, err := cache.Get(cacheKeySuffix)
	require.NoError(t, err)
	require.False(t, found)
	require.False(t, ShouldSkipRetryAfterChannelAffinityFailure(ctx))
}

func TestChannelAffinityHitCodexTemplatePassHeadersEffective(t *testing.T) {
	gin.SetMode(gin.TestMode)

	setting := operation_setting.GetChannelAffinitySetting()
	require.NotNil(t, setting)

	var codexRule *operation_setting.ChannelAffinityRule
	for i := range setting.Rules {
		rule := &setting.Rules[i]
		if strings.EqualFold(strings.TrimSpace(rule.Name), "codex cli trace") {
			codexRule = rule
			break
		}
	}
	require.NotNil(t, codexRule)

	affinityValue := fmt.Sprintf("pc-hit-%d", time.Now().UnixNano())
	cacheKeySuffix := buildChannelAffinityCacheKeySuffix(*codexRule, "gpt-5", "default", affinityValue)

	cache := getChannelAffinityCache()
	require.NoError(t, cache.SetWithTTL(cacheKeySuffix, 9527, time.Minute))
	t.Cleanup(func() {
		_, _ = cache.DeleteMany([]string{cacheKeySuffix})
	})

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(fmt.Sprintf(`{"prompt_cache_key":"%s"}`, affinityValue)))
	ctx.Request.Header.Set("Content-Type", "application/json")

	channelID, found := GetPreferredChannelByAffinity(ctx, "gpt-5", "default")
	require.True(t, found)
	require.Equal(t, 9527, channelID)

	baseOverride := map[string]any{
		"temperature": 0.2,
	}
	mergedOverride, applied := ApplyChannelAffinityOverrideTemplate(ctx, baseOverride)
	require.True(t, applied)
	require.Equal(t, 0.2, mergedOverride["temperature"])

	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{
			"Originator": "Codex CLI",
			"Session_id": "sess-123",
			"User-Agent": "codex-cli-test",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: mergedOverride,
			HeadersOverride: map[string]any{
				"X-Static": "legacy-static",
			},
		},
	}

	_, err := relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"gpt-5"}`), info)
	require.NoError(t, err)
	require.True(t, info.UseRuntimeHeadersOverride)

	require.Equal(t, "legacy-static", info.RuntimeHeadersOverride["x-static"])
	require.Equal(t, "Codex CLI", info.RuntimeHeadersOverride["originator"])
	require.Equal(t, "sess-123", info.RuntimeHeadersOverride["session_id"])
	require.Equal(t, "codex-cli-test", info.RuntimeHeadersOverride["user-agent"])

	_, exists := info.RuntimeHeadersOverride["x-codex-beta-features"]
	require.False(t, exists)
	_, exists = info.RuntimeHeadersOverride["x-codex-turn-metadata"]
	require.False(t, exists)
}

func TestMidjourneyPolicyAcceptance(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		code       int
		properties map[string]any
		requestErr error
		accepted   bool
		reason     string
	}{
		{name: "submitted", status: 200, code: 1, accepted: true},
		{name: "existing task", status: 200, code: 21, accepted: true},
		{name: "queued", status: 200, code: 22, accepted: true},
		{name: "HTTP 200 with rejected prompt", status: 200, code: 24, reason: "non_retryable_error"},
		{name: "failed existing task", status: 200, code: 21, properties: map[string]any{"status": "FAILURE"}, reason: "task_accepted"},
		{name: "HTTP failure", status: 502, code: 1, reason: "non_retryable_error"},
		{name: "ambiguous transport failure", status: 502, requestErr: errors.New("connection reset"), reason: "non_retryable_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/mj/submit/imagine", strings.NewReader(`{}`))
			ctx.Set("channel_id", 7)
			state := RequestPolicy(ctx)
			state.BeginAttempt(&model.Channel{Id: 7}, "default")
			response := &dto.MidjourneyResponseWithStatusCode{StatusCode: tc.status, Response: dto.MidjourneyResponse{Code: tc.code, Properties: tc.properties}}
			accepted := RecordMidjourneyPolicyResponse(ctx, response, tc.requestErr)
			assert.Equal(t, tc.accepted, accepted)
			assert.False(t, state.Successful, "acceptance alone must not bind before local processing finishes")
			if accepted {
				MarkRequestPolicySuccess(ctx, nil)
				assert.True(t, state.Successful)
				return
			}
			events := state.Events()
			require.Len(t, events, 3)
			assert.Equal(t, PolicyDecision{Action: "failure", Reason: "upstream_failure", Source: "upstream"}, events[1].Decision)
			assert.Equal(t, tc.status, events[1].Status)
			assert.Equal(t, PolicyDecision{Action: "stop", Reason: tc.reason, Source: "system"}, events[2].Decision, "submissions are never replayed")
		})
	}
}

func TestSessionRulesInheritOrOverrideGlobalDefault(t *testing.T) {
	setting := operation_setting.GetChannelAffinitySetting()
	previous := *setting
	t.Cleanup(func() { *setting = previous })
	for _, globalMode := range []string{"", "off", "prefer", "strict"} {
		for _, tc := range []struct {
			name, mode, expected string
			skipRetry            bool
		}{
			{name: "inherit", mode: "inherit", expected: globalMode},
			{name: "override-strict", mode: "strict", expected: "strict"},
			{name: "override-prefer", mode: "prefer", expected: "prefer", skipRetry: true},
			{name: "override-off", mode: "off", expected: "off", skipRetry: true},
			{name: "legacy-strict", expected: "strict", skipRetry: true},
			{name: "legacy-prefer", expected: "prefer"},
		} {
			t.Run(globalMode+"/"+tc.name, func(t *testing.T) {
				expected := tc.expected
				if expected == "" {
					expected = "prefer"
				}
				source := "session_rule"
				if tc.mode == "inherit" {
					source = "global"
				}
				rule := operation_setting.ChannelAffinityRule{
					Name: tc.name, ModelRegex: []string{"^test-model$"},
					KeySources:  []operation_setting.ChannelAffinityKeySource{{Type: "request_header", Key: "X-Session"}},
					SessionMode: tc.mode, SkipRetryOnFailure: tc.skipRetry,
					ParamOverrideTemplate: map[string]any{"temperature": 0}, IncludeRuleName: true,
				}
				encoded, err := common.Marshal([]operation_setting.ChannelAffinityRule{rule})
				require.NoError(t, err)
				snapshot, err := model.BuildRequestPolicy(map[string]string{"RetryTimes": "2", "channel_affinity_setting.enabled": "true", "channel_affinity_setting.session_mode": globalMode, "channel_affinity_setting.rules": string(encoded)})
				require.NoError(t, err)
				*setting = snapshot.Affinity
				key := t.Name()
				cacheKey := buildChannelAffinityCacheKeySuffix(rule, "test-model", "default", key)
				cache := getChannelAffinityCache()
				require.NoError(t, cache.SetWithTTL(cacheKey, 1, time.Minute))
				t.Cleanup(func() { _, err := cache.DeleteMany([]string{cacheKey}); assert.NoError(t, err) })
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				ctx.Request.Header.Set("X-Session", key)
				state := RequestPolicy(ctx)
				channelID, found := GetPreferredChannelByAffinity(ctx, "test-model", "default")
				assert.Equal(t, expected != "off", found)
				if found {
					assert.Equal(t, 1, channelID)
				}
				assert.Equal(t, expected, state.SessionMode)
				assert.Equal(t, source, state.SessionModeSource)
				assert.Equal(t, expected == "strict", ShouldSkipRetryAfterChannelAffinityFailure(ctx))
				decision := DecideRelayRetry(ctx, types.NewOpenAIError(errors.New("upstream"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests), 2)
				if expected == "strict" {
					assert.Equal(t, PolicyDecision{Action: "stop", Reason: "strict_session", Source: source}, decision)
				} else {
					assert.Equal(t, "retry", decision.Action)
				}
				events := state.Events()
				require.Len(t, events, 1)
				assert.Equal(t, PolicyDecision{Action: "match", Reason: "session_rule_matched", Source: "session_rule"}, events[0].Decision)
				assert.Equal(t, tc.name, events[0].Rule)
				transformed, applied := ApplyChannelAffinityOverrideTemplate(ctx, nil)
				assert.True(t, applied, "session behavior does not disable request transforms")
				assert.EqualValues(t, 0, transformed["temperature"])
				if expected == "off" {
					ctx.Set("channel_id", 9)
					RecordChannelAffinity(ctx, 9)
					cached, found, err := cache.Get(cacheKey)
					require.NoError(t, err)
					assert.True(t, found)
					assert.Equal(t, 1, cached, "off does not refresh session bindings")
					_, err = cache.DeleteMany([]string{cacheKey})
					require.NoError(t, err)
					RecordChannelAffinity(ctx, 9)
					_, found, err = cache.Get(cacheKey)
					require.NoError(t, err)
					assert.False(t, found, "off does not establish session bindings")
				}
			})
		}
	}
}

func setupAffinityReserveTestCache(t *testing.T, useRedis bool) (*cachex.HybridCache[int], *miniredis.Miniredis) {
	t.Helper()
	prevCache := channelAffinityCache
	prevRedisEnabled := common.RedisEnabled
	prevRDB := common.RDB

	var mr *miniredis.Miniredis
	var rdb *redis.Client
	if useRedis {
		mr = miniredis.RunT(t)
		rdb = redis.NewClient(&redis.Options{Addr: mr.Addr()})
		common.RDB = rdb
		common.RedisEnabled = true
	} else {
		common.RDB = nil
		common.RedisEnabled = false
	}

	// Ensure once has fired before swapping the singleton cache for this test.
	_ = getChannelAffinityCache()
	testCache := cachex.NewHybridCache[int](cachex.HybridCacheConfig[int]{
		Namespace:  cachex.Namespace(channelAffinityCacheNamespace),
		Redis:      rdb,
		RedisCodec: cachex.IntCodec{},
		RedisEnabled: func() bool {
			return useRedis
		},
		Memory: func() *hot.HotCache[string, int] {
			return hot.NewHotCache[string, int](hot.LRU, 1000).
				WithTTL(time.Hour).
				Build()
		},
	})
	channelAffinityCache = testCache

	t.Cleanup(func() {
		channelAffinityCache = prevCache
		common.RedisEnabled = prevRedisEnabled
		common.RDB = prevRDB
		if rdb != nil {
			_ = rdb.Close()
		}
	})
	return testCache, mr
}

func configureAffinityRuleForReserveTest(t *testing.T, switchOnSuccess bool) operation_setting.ChannelAffinityRule {
	t.Helper()
	setting := operation_setting.GetChannelAffinitySetting()
	prev := *setting
	t.Cleanup(func() { *setting = prev })

	rule := operation_setting.ChannelAffinityRule{
		Name:              "opencode-chat-session",
		ModelRegex:        []string{"^deepseek-.*", "^claude-.*"},
		PathRegex:         []string{"/(chat/completions|messages)$"},
		KeySources:        []operation_setting.ChannelAffinityKeySource{{Type: "request_header", Key: "x-opencode-session"}},
		TTLSeconds:        1800,
		SessionMode:       "prefer",
		IncludeRuleName:   true,
		IncludeUsingGroup: true,
	}
	*setting = operation_setting.ChannelAffinitySetting{
		Enabled:               true,
		SessionMode:           "prefer",
		SwitchOnSuccess:       switchOnSuccess,
		KeepOnChannelDisabled: false,
		MaxEntries:            1000,
		DefaultTTLSeconds:     3600,
		Rules:                 []operation_setting.ChannelAffinityRule{rule},
	}
	return rule
}

func newAffinityTestGinContext(path, sessionID, group string) *gin.Context {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, path, nil)
	ctx.Request.Header.Set("x-opencode-session", sessionID)
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, group)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, group)
	return ctx
}

func TestSelectChannelForRequestReservesAffinityBeforeUpstream(t *testing.T) {
	for _, useRedis := range []bool{false, true} {
		mode := "memory"
		if useRedis {
			mode = "redis"
		}
		t.Run(mode, func(t *testing.T) {
			db := setupChannelSelectAutoGroupsTest(t)
			common.MemoryCacheEnabled = true
			const group = "shared-deepseek"
			const modelName = "deepseek-v4.1-flash"
			for _, id := range []int{101, 102, 103, 104, 105} {
				createPriorityTestChannel(t, db, id, group, modelName, 10)
			}
			model.InitChannelCache()

			cache, mr := setupAffinityReserveTestCache(t, useRedis)
			rule := configureAffinityRuleForReserveTest(t, true)
			sessionID := "sess-concurrent-new-" + mode
			cacheKeySuffix := buildChannelAffinityCacheKeySuffix(rule, modelName, group, sessionID)

			// Simulate concurrent naming + first-message requests on a brand-new session.
			const concurrentReqs = 8
			selectedIDs := make([]int, concurrentReqs)
			ctxs := make([]*gin.Context, concurrentReqs)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range concurrentReqs {
				ctxs[i] = newAffinityTestGinContext("/v1/chat/completions", sessionID, group)
				wg.Go(func() {
					<-start
					retry := 0
					ch, _, selectErr := SelectChannelForRequest(ctxs[i], modelName, &RetryParam{
						Ctx:         ctxs[i],
						ModelName:   modelName,
						TokenGroup:  group,
						RequestPath: "/v1/chat/completions",
						Retry:       &retry,
					})
					require.Nil(t, selectErr)
					require.NotNil(t, ch)
					selectedIDs[i] = ch.Id
				})
			}
			close(start)
			wg.Wait()

			winner := selectedIDs[0]
			require.GreaterOrEqual(t, winner, 101)
			for i := range concurrentReqs {
				assert.Equal(t, winner, selectedIDs[i], "all concurrent first-turn requests must route to the same channel")
			}

			// Before any upstream completes, the cache already holds the short-TTL reservation.
			stored, found, err := cache.Get(cacheKeySuffix)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, winner, stored)
			if mr != nil {
				ttl := mr.TTL(cache.FullKey(cacheKeySuffix))
				assert.Greater(t, ttl, time.Duration(0))
				assert.LessOrEqual(t, ttl, defaultChannelAffinityReserveTTL)
			}

			// After upstream succeeds, RecordChannelAffinity promotes TTL to the full rule TTL.
			ctxs[0].Set("channel_id", winner)
			RecordChannelAffinity(ctxs[0], winner)
			if mr != nil {
				ttl := mr.TTL(cache.FullKey(cacheKeySuffix))
				assert.Greater(t, ttl, defaultChannelAffinityReserveTTL)
				assert.LessOrEqual(t, ttl, 1800*time.Second)
			}
		})
	}
}

func TestChannelAffinityReservationReleaseAndSiblingProtection(t *testing.T) {
	for _, useRedis := range []bool{false, true} {
		mode := "memory"
		if useRedis {
			mode = "redis"
		}
		t.Run(mode, func(t *testing.T) {
			db := setupChannelSelectAutoGroupsTest(t)
			common.MemoryCacheEnabled = true
			const group = "shared-deepseek"
			const modelName = "deepseek-v4.1-flash"
			createPriorityTestChannel(t, db, 101, group, modelName, 10)
			createPriorityTestChannel(t, db, 102, group, modelName, 10)
			model.InitChannelCache()

			cache, _ := setupAffinityReserveTestCache(t, useRedis)
			rule := configureAffinityRuleForReserveTest(t, false)

			// 1. Failing sole reserver releases its tentative binding immediately.
			sessFail := "sess-fail-release-" + mode
			keyFail := buildChannelAffinityCacheKeySuffix(rule, modelName, group, sessFail)
			ctxA := newAffinityTestGinContext("/v1/chat/completions", sessFail, group)
			retryA := 0
			chA, _, selectErr := SelectChannelForRequest(ctxA, modelName, &RetryParam{
				Ctx: ctxA, ModelName: modelName, TokenGroup: group, RequestPath: "/v1/chat/completions", Retry: &retryA,
			})
			require.Nil(t, selectErr)
			require.NotNil(t, chA)
			assert.True(t, ReleaseChannelAffinityReservation(ctxA))
			_, found, err := cache.Get(keyFail)
			require.NoError(t, err)
			assert.False(t, found)

			// 2. Failing reserver must NOT delete a binding already confirmed by a concurrent sibling.
			sessConfirmed := "sess-sibling-confirmed-" + mode
			keyConfirmed := buildChannelAffinityCacheKeySuffix(rule, modelName, group, sessConfirmed)
			ctxFirst := newAffinityTestGinContext("/v1/chat/completions", sessConfirmed, group)
			retry1 := 0
			chFirst, _, selectErr := SelectChannelForRequest(ctxFirst, modelName, &RetryParam{
				Ctx: ctxFirst, ModelName: modelName, TokenGroup: group, RequestPath: "/v1/chat/completions", Retry: &retry1,
			})
			require.Nil(t, selectErr)

			ctxSibling := newAffinityTestGinContext("/v1/chat/completions", sessConfirmed, group)
			retry2 := 0
			chSibling, _, selectErr := SelectChannelForRequest(ctxSibling, modelName, &RetryParam{
				Ctx: ctxSibling, ModelName: modelName, TokenGroup: group, RequestPath: "/v1/chat/completions", Retry: &retry2,
			})
			require.Nil(t, selectErr)
			assert.Equal(t, chFirst.Id, chSibling.Id)

			// Sibling finishes first and confirms binding with full 1800s TTL.
			ctxSibling.Set("channel_id", chSibling.Id)
			RecordChannelAffinity(ctxSibling, chSibling.Id)

			// Original reserver later fails; release must leave confirmed binding intact.
			assert.False(t, ReleaseChannelAffinityReservation(ctxFirst))
			stored, found, err := cache.Get(keyConfirmed)
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, chFirst.Id, stored)

			// 3. Reserver that retries onto another channel updates the binding even when SwitchOnSuccess=false.
			sessRetry := "sess-reserver-retry-" + mode
			keyRetry := buildChannelAffinityCacheKeySuffix(rule, modelName, group, sessRetry)
			ctxRetry := newAffinityTestGinContext("/v1/chat/completions", sessRetry, group)
			retry3 := 0
			chInitial, _, selectErr := SelectChannelForRequest(ctxRetry, modelName, &RetryParam{
				Ctx: ctxRetry, ModelName: modelName, TokenGroup: group, RequestPath: "/v1/chat/completions", Retry: &retry3,
			})
			require.Nil(t, selectErr)
			altID := 102
			if chInitial.Id == 102 {
				altID = 101
			}
			ctxRetry.Set("channel_id", altID)
			RecordChannelAffinity(ctxRetry, chInitial.Id)
			stored, found, err = cache.Get(keyRetry)
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, altID, stored)
		})
	}
}

func TestChannelAffinityIncompatibleFallbackDoesNotOverwriteWinner(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	common.MemoryCacheEnabled = true
	const group = "shared-deepseek"
	// #101 only supports deepseek-v4.1-flash; #102 only supports claude-opus-4-8.
	createPriorityTestChannel(t, db, 101, group, "deepseek-v4.1-flash", 10)
	createPriorityTestChannel(t, db, 102, group, "claude-opus-4-8", 10)
	model.InitChannelCache()

	cache, _ := setupAffinityReserveTestCache(t, true)
	rule := configureAffinityRuleForReserveTest(t, true)
	sessionID := "sess-cross-model"
	cacheKeySuffix := buildChannelAffinityCacheKeySuffix(rule, "deepseek-v4.1-flash", group, sessionID)

	// Simulate microsecond race: ctxA and ctxB both pass Get before ctxA reserves #101.
	ctxA := newAffinityTestGinContext("/v1/chat/completions", sessionID, group)
	ctxB := newAffinityTestGinContext("/v1/chat/completions", sessionID, group)

	// Pre-evaluate rule on ctxB while cache is still empty (MISS), then let ctxA reserve #101.
	_, found := GetPreferredChannelByAffinity(ctxB, "claude-opus-4-8", group)
	require.False(t, found)

	retryA := 0
	chA, _, selectErr := SelectChannelForRequest(ctxA, "deepseek-v4.1-flash", &RetryParam{
		Ctx: ctxA, ModelName: "deepseek-v4.1-flash", TokenGroup: group, RequestPath: "/v1/chat/completions", Retry: &retryA,
	})
	require.Nil(t, selectErr)
	assert.Equal(t, 101, chA.Id)

	// ctxB now calls SelectChannelForRequest with claude-opus-4-8: #101 is incompatible,
	// so ctxB falls back to #102 and must NOT clobber #101 on completion.
	winnerID, reservedBySelf, ok := ReserveChannelAffinity(ctxB, 102)
	require.True(t, ok)
	assert.False(t, reservedBySelf)
	assert.Equal(t, 101, winnerID)
	MarkChannelAffinitySkipRecord(ctxB)
	ctxB.Set("channel_id", 102)
	RecordChannelAffinity(ctxB, 102)

	stored, found, err := cache.Get(cacheKeySuffix)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, 101, stored)
}

func TestChannelAffinityCooldownBypassStillSwitchesOnSuccess(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	common.MemoryCacheEnabled = true
	const group = "shared-deepseek"
	const modelName = "deepseek-v4.1-flash"
	createPriorityTestChannel(t, db, 101, group, modelName, 10)
	createPriorityTestChannel(t, db, 102, group, modelName, 10)
	model.InitChannelCache()

	cache, _ := setupAffinityReserveTestCache(t, true)
	rule := configureAffinityRuleForReserveTest(t, true)
	sessionID := "sess-cooldown-bypass"
	cacheKeySuffix := buildChannelAffinityCacheKeySuffix(rule, modelName, group, sessionID)

	require.NoError(t, cache.SetWithTTL(cacheKeySuffix, 101, 1800*time.Second))
	markChannelCooldownForTest(t, 101)

	ctx := newAffinityTestGinContext("/v1/chat/completions", sessionID, group)
	retry := 0
	ch, _, selectErr := SelectChannelForRequest(ctx, modelName, &RetryParam{
		Ctx: ctx, ModelName: modelName, TokenGroup: group, RequestPath: "/v1/chat/completions", Retry: &retry,
	})
	require.Nil(t, selectErr)
	require.NotNil(t, ch)
	assert.Equal(t, 102, ch.Id)

	ctx.Set("channel_id", 102)
	RecordChannelAffinity(ctx, 102)
	stored, found, err := cache.Get(cacheKeySuffix)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, 102, stored)
}

func markChannelCooldownForTest(t *testing.T, channelID int) {
	t.Helper()
	SetChannelCooldown(channelID, 30*time.Second)
	t.Cleanup(func() { channelCooldowns.Delete(channelID) })
}
