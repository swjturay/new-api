package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestZhipuChannelSync(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.UserAccessToken{}, &model.Option{}, &model.SystemTask{}))
	logDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := logDB.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	previousLogDB := model.LOG_DB
	model.LOG_DB = logDB
	t.Cleanup(func() {
		model.LOG_DB = previousLogDB
		require.NoError(t, conn.Close())
	})
	require.NoError(t, logDB.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	client := service.GetHttpClient()
	if client == nil {
		client = http.DefaultClient
	}
	oldTransport, oldCache := client.Transport, common.MemoryCacheEnabled
	t.Cleanup(func() { client.Transport, common.MemoryCacheEnabled = oldTransport, oldCache })
	t.Cleanup(service.ConfigureZhipuTelemetry)
	t.Setenv("ZHIPU_SYNC_ENABLED", "true")
	t.Setenv("ZHIPU_SYNC_AUTO_LINKAGE", "true")
	t.Setenv("ZHIPU_SYNC_INTERVAL_SECONDS", "30")
	service.ConfigureZhipuTelemetry()

	assertChannelRoutePermission(t, http.MethodGet, "/zhipu/status", authz.ChannelRead, controller.GetZhipuStatus)
	assertChannelRoutePermission(t, http.MethodPost, "/zhipu/sync", authz.ChannelOperate, controller.SyncZhipu)
	assertChannelRoutePermission(t, http.MethodPost, "/:id/zhipu/sync", authz.ChannelOperate, controller.SyncZhipu)
	engine := gin.New()
	SetApiRouter(engine)
	admin := model.User{Username: "zhipu-admin", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&admin).Error)
	var version string
	require.NoError(t, model.LOG_DB.Raw("SELECT sqlite_version()").Scan(&version).Error)
	t.Logf("database: SQLite %s", version)
	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	raw := model.AccessTokenPrefix + suffix
	token := model.UserAccessToken{Name: "zhipu", TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
	require.NoError(t, token.SetScopes([]string{"channel:read", "channel:operate"}))
	require.NoError(t, model.CreateUserAccessToken(admin.Id, &token, service.AccessTokenMaxPerUser))

	const key = "fixture/secret+token"
	const storedKey = "  " + key + "  "
	escapedKey := url.QueryEscape(key)
	request := func(method, path string, code int, out any) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/channel"+path, nil)
		req.Header.Set("Authorization", "Bearer "+raw)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, code, rec.Code, rec.Body.String())
		require.NotContains(t, rec.Body.String(), key)
		require.NotContains(t, rec.Body.String(), escapedKey)
		var envelope struct {
			Success bool
			Data    common.RawMessage
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &envelope))
		require.Equal(t, code == 200, envelope.Success)
		if out != nil {
			require.NoError(t, common.Unmarshal(envelope.Data, out))
		}
	}

	ch := model.Channel{Type: constant.ChannelTypeZhipu_v4, BaseURL: new("glm-coding-plan"), Key: storedKey,
		AutoBan: new(1), Models: "glm-fixture", Group: "default", Name: "zhipu-fixture",
		OtherInfo: `{"large":9007199254740993}`}
	require.NoError(t, ch.Insert())
	for i, entry := range []struct {
		kind, age int
		content   string
	}{
		{model.LogTypeConsume, 5, ""}, {model.LogTypeConsume, 10, ""},
		{model.LogTypeError, 50, "status 429"}, {model.LogTypeError, 60, "1305"},
		{model.LogTypeError, 80, "Too Many Requests"}, {model.LogTypeError, 90, "访问量过大"},
		{model.LogTypeError, 120, "invalid model"}, {model.LogTypeError, 3601, "overloaded"},
	} {
		require.NoError(t, model.LOG_DB.Create(&model.Log{ChannelId: ch.Id, Type: entry.kind,
			CreatedAt: time.Now().Unix() - int64(entry.age), Content: entry.content, RequestId: fmt.Sprint(i)}).Error)
	}
	common.MemoryCacheEnabled = true
	model.InitChannelCache()

	var state service.ZhipuStatus
	request(http.MethodGet, "/zhipu/status", 200, &state)
	assert.True(t, state.Configured && state.Enabled && state.AutoLinkage)
	assert.Equal(t, 60, state.IntervalSeconds)
	assert.Equal(t, 1, state.ChannelCount)

	const monthly = `{"type":"TIME_LIMIT","unit":5,"percentage":40,"currentValue":20,"usage":50,"remaining":30,"usageDetails":[{"modelCode":"web-search","usage":20}]}`
	tokenWeekly := `{"success":true,"code":200,"data":{"level":"max","limits":[` +
		`{"type":"TOKENS_LIMIT","unit":6,"percentage":31,"nextResetTime":"2026-12-07T00:00:00Z"},` +
		`{"type":"TOKENS_LIMIT","unit":3,"percentage":72,"currentValue":720,"usage":1000,"remaining":280,"nextResetTime":1796688000000},` +
		`{"type":"CREDIT_LIMIT","unit":3,"percentage":100},` + monthly + `]}}`
	tokenOnly := `{"code":200,"data":{"level":"lite","limits":[{"type":"TOKENS_LIMIT","percentage":0},` + monthly + `]}}`
	credit := `{"code":"200","data":{"planLevel":"pro","limits":[` +
		`{"type":"CREDIT_LIMIT","unit":6,"percentage":49,"nextResetTime":"2026-12-07T00:00:00Z"},` +
		`{"type":"CREDIT_LIMIT","unit":3,"percentage":28,"currentValue":28.5,"usage":100,"nextResetTime":1796688000000}]}}`

	body, httpStatus := tokenWeekly, http.StatusOK
	host, query, organization, project := "open.bigmodel.cn", "", "", ""
	client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "https", r.URL.Scheme)
		assert.Equal(t, host, r.URL.Host)
		assert.Equal(t, "/api/monitor/usage/quota/limit", r.URL.Path)
		assert.Equal(t, query, r.URL.RawQuery)
		assert.Equal(t, organization, r.Header.Get("bigmodel-organization"))
		assert.Equal(t, project, r.Header.Get("bigmodel-project"))
		assert.Equal(t, key, r.Header.Get("Authorization"))
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Equal(t, "en-US,en", r.Header.Get("Accept-Language"))
		if httpStatus == http.StatusFound {
			w.Header().Set("Location", "https://redirect.invalid/steal")
		}
		w.WriteHeader(httpStatus)
		io.WriteString(w, body)
	})

	path := fmt.Sprintf("/%d/zhipu/sync", ch.Id)
	var response struct {
		ChannelID int `json:"channel_id"`
		Status    int
		Telemetry model.ChannelZhipuTelemetry `json:"zhipu_telemetry"`
		Detail    model.ChannelBalanceDetail  `json:"balance_detail"`
	}
	get := func() *model.Channel {
		t.Helper()
		stored, err := model.GetChannelById(ch.Id, true)
		require.NoError(t, err)
		return stored
	}
	sync := func() model.ChannelZhipuTelemetry {
		t.Helper()
		response.Telemetry = model.ChannelZhipuTelemetry{}
		request(http.MethodPost, path, 200, &response)
		require.Equal(t, ch.Id, response.ChannelID)
		return response.Telemetry
	}
	telemetry := sync()
	require.NotNil(t, telemetry.Window5h)
	require.NotNil(t, telemetry.WindowWeekly)
	require.NotNil(t, telemetry.WindowMonthly)
	assert.Equal(t, "token", telemetry.QuotaMode)
	assert.Equal(t, "max", telemetry.PlanLevel)
	assert.Equal(t, 72., telemetry.Window5h.UsedPercent)
	assert.Equal(t, 31., telemetry.WindowWeekly.UsedPercent)
	assert.Equal(t, 720., *telemetry.Window5h.Used)
	assert.Equal(t, 1000., *telemetry.Window5h.Limit)
	assert.Equal(t, 280., *telemetry.Window5h.Remaining)
	assert.Equal(t, "2026-12-07 08:00:00", telemetry.WindowWeekly.ResetAtDisplay)
	assert.Equal(t, []model.ZhipuMCPUsageDetail{{ModelCode: "web-search", Usage: 20}}, telemetry.WindowMonthly.UsageDetails)
	assert.Equal(t, int64(6), telemetry.Requests1h)
	assert.Equal(t, int64(4), telemetry.RateLimit1h)
	require.NotNil(t, telemetry.RateLimitRate1h)
	assert.Equal(t, 66.7, *telemetry.RateLimitRate1h)
	require.Len(t, response.Detail.Windows, 2)
	assert.Equal(t, "5小时额度", response.Detail.Windows[0].Name["zh"])
	assert.Equal(t, telemetry.Window5h.ResetAt, response.Detail.Windows[0].ResetAt)
	assert.Equal(t, "Weekly quota", response.Detail.Windows[1].Name["en"])
	assert.Contains(t, get().OtherInfo, "9007199254740993")
	for _, path := range []string{fmt.Sprintf("/%d", ch.Id), "/", "/search?keyword=zhipu-fixture"} {
		var data common.RawMessage
		request(http.MethodGet, path, 200, &data)
		assert.Contains(t, string(data), `"zhipu_telemetry":{"plan_level":"max"`)
	}
	body = tokenOnly
	telemetry = sync()
	assert.Nil(t, telemetry.WindowWeekly)
	assert.NotNil(t, telemetry.WindowMonthly)
	assert.Equal(t, "lite", telemetry.PlanLevel)
	require.Len(t, response.Detail.Windows, 1)
	body = credit
	telemetry = sync()
	assert.Equal(t, "credit", telemetry.QuotaMode)
	assert.Equal(t, "pro", telemetry.PlanLevel)
	require.NotNil(t, telemetry.Window5h)
	require.NotNil(t, telemetry.WindowWeekly)
	assert.Equal(t, 28., telemetry.Window5h.UsedPercent)
	assert.Equal(t, 49., telemetry.WindowWeekly.UsedPercent)

	for _, tc := range []struct {
		code         int
		body, status string
	}{
		{200, `{"data":{"limits":[{"type":"TOKENS_LIMIT","unit":3,"percentage":100,"nextResetTime":"2026-12-07T00:00:00Z"}]}}`, "quota_5h_exhausted"},
		{200, `{"data":{"limits":[{"type":"CREDIT_LIMIT","unit":6,"percentage":100}]}}`, "quota_weekly_exhausted"},
		{401, key, "auth_error"},
		{403, escapedKey, "auth_error"},
	} {
		httpStatus, body = tc.code, tc.body
		telemetry = sync()
		assert.Equal(t, common.ChannelStatusAutoDisabled, response.Status)
		assert.Equal(t, tc.status, telemetry.Status)
		assert.NotEmpty(t, response.Detail.Error)
		if tc.status == "auth_error" {
			assert.Equal(t, fmt.Sprintf("Authentication failed (HTTP %d)", tc.code), telemetry.SyncError)
			assert.NotNil(t, telemetry.Window5h)
			assert.NotNil(t, telemetry.WindowWeekly)
		}
		if tc.status == "quota_5h_exhausted" {
			assert.Contains(t, get().GetOtherInfo()["status_reason"], "2026-12-07 08:00:00")
		}
		selected, err := model.GetRandomSatisfiedChannel("default", "glm-fixture", 0, nil)
		require.NoError(t, err)
		assert.Nil(t, selected)
		httpStatus, body = 200, tokenWeekly
		assert.Equal(t, "normal", sync().Status)
		assert.Equal(t, common.ChannelStatusEnabled, response.Status)
		selected, err = model.GetRandomSatisfiedChannel("default", "glm-fixture", 0, nil)
		require.NoError(t, err)
		require.NotNil(t, selected)
		assert.Equal(t, ch.Id, selected.Id)
	}

	before := get().OtherInfo
	for _, tc := range []struct {
		code int
		body string
	}{
		{200, `{"data":{"limits":[{"type":"TOKENS_LIMIT","percentage":"NaN"},` + monthly + `]}}`},
		{200, fmt.Sprintf(`{"success":false,"code":200,"msg":%q}`, key)},
		{200, fmt.Sprintf(`{"code":401,"msg":%q}`, escapedKey)},
		{302, ""},
		{502, storedKey},
	} {
		httpStatus, body = tc.code, tc.body
		request(http.MethodPost, path, 502, nil)
		assert.Equal(t, before, get().OtherInfo)
		assert.Equal(t, common.ChannelStatusEnabled, get().Status)
	}
	var summary service.ZhipuSyncSummary
	request(http.MethodPost, "/zhipu/sync", 502, &summary)
	require.Len(t, summary.Errors, 1)
	request(http.MethodGet, "/zhipu/status", 200, &state)
	assert.NotZero(t, state.LastSyncedAt)
	assert.NotEmpty(t, state.LastError)

	body, httpStatus = tokenWeekly, 200
	require.True(t, model.UpdateChannelStatus(ch.Id, "", common.ChannelStatusManuallyDisabled, "manual"))
	sync()
	assert.Equal(t, common.ChannelStatusManuallyDisabled, response.Status)
	require.True(t, model.UpdateChannelStatus(ch.Id, "", common.ChannelStatusEnabled, "manual"))
	require.NoError(t, model.DB.Model(&ch).Update("auto_ban", 0).Error)
	httpStatus = 401
	sync()
	assert.Equal(t, common.ChannelStatusEnabled, response.Status)

	httpStatus = 200
	organization, project, host, query = "org-fixture", "project-fixture", "api.z.ai", "type=2"
	require.NoError(t, model.DB.Model(&ch).Update("header_override", `{"BigModel-Organization":"org-fixture","bigmodel-project":"project-fixture"}`).Error)
	edit := model.Channel{Id: ch.Id, BaseURL: new("glm-coding-plan-international")}
	require.NoError(t, edit.Update())
	assert.Nil(t, get().GetZhipuTelemetry())
	assert.Nil(t, get().GetBalanceDetail())
	body = fmt.Sprintf(`{"data":{"level":%q,"limits":[{"type":"TOKENS_LIMIT","percentage":1},{"type":"TIME_LIMIT","unit":5,"percentage":1,"usageDetails":[{"modelCode":%q,"usage":1}]}]}}`, storedKey+"|"+escapedKey, key)
	telemetry = sync()
	assert.Equal(t, "[redacted]|[redacted]", telemetry.PlanLevel)
	assert.Equal(t, "[redacted]", telemetry.WindowMonthly.UsageDetails[0].ModelCode)
	assert.NotContains(t, get().OtherInfo, key)
	assert.NotContains(t, get().OtherInfo, escapedKey)
	edit = model.Channel{Id: ch.Id, Name: "renamed"}
	require.NoError(t, edit.Update())
	assert.Equal(t, &telemetry, get().GetZhipuTelemetry())
	forged := model.Channel{Id: ch.Id, OtherInfo: `{"zhipu_telemetry":{"status":"forged"},"balance_detail":{},"edited":true}`}
	require.NoError(t, forged.Update())
	assert.Equal(t, &telemetry, get().GetZhipuTelemetry())
	assert.Equal(t, true, get().GetOtherInfo()["edited"])

	stale := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "unlinked", OtherInfo: get().OtherInfo}
	require.NoError(t, model.DB.Create(&stale).Error)
	failed := model.Channel{Type: constant.ChannelTypeZhipu_v4, BaseURL: ch.BaseURL}
	require.NoError(t, model.DB.Create(&failed).Error)
	request(http.MethodPost, "/zhipu/sync", 200, &summary)
	assert.Equal(t, 1, summary.Synced)
	require.Len(t, summary.Errors, 1)
	cleared, err := model.GetChannelById(stale.Id, false)
	require.NoError(t, err)
	assert.Nil(t, cleared.GetZhipuTelemetry())
	assert.Nil(t, cleared.GetBalanceDetail())

	edit = model.Channel{Id: ch.Id, Type: constant.ChannelTypeOpenAI}
	require.NoError(t, edit.Update())
	assert.Nil(t, get().GetZhipuTelemetry())
	assert.Nil(t, get().GetBalanceDetail())
	edit = model.Channel{Id: ch.Id, Type: constant.ChannelTypeZhipu_v4}
	require.NoError(t, edit.Update())
	sync()
	rotated, err := model.UpdateChannelLocked(ch.Id, func(stored *model.Channel) error {
		stored.Key = "rotated"
		return nil
	})
	require.NoError(t, err)
	assert.Nil(t, rotated.GetZhipuTelemetry())
	assert.Nil(t, rotated.GetBalanceDetail())

	require.NoError(t, model.DB.Model(&ch).Update("key", storedKey).Error)
	sync()
	edit = model.Channel{Id: ch.Id, ChannelInfo: model.ChannelInfo{IsMultiKey: true}}
	require.NoError(t, edit.Update())
	assert.Nil(t, get().GetZhipuTelemetry())
	assert.Nil(t, get().GetBalanceDetail())
	request(http.MethodPost, path, 404, nil)
}
