package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCPRChannelSync(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.SystemTask{}, &model.UserAccessToken{}, &model.Option{}))
	// A separately configured log database is common in production.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	oldLogDB := model.LOG_DB
	model.LOG_DB = db
	t.Cleanup(func() {
		model.LOG_DB = oldLogDB
		conn, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, conn.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}))
	var version string
	require.NoError(t, db.Raw("SELECT sqlite_version()").Scan(&version).Error)
	t.Logf("CPR integration database: SQLite %s", version)
	assertChannelRoutePermission(t, "GET", "/cpr/status", authz.ChannelRead, controller.GetCPRStatus)
	assertChannelRoutePermission(t, "POST", "/cpr/sync", authz.ChannelOperate, controller.SyncCPR)
	assertChannelRoutePermission(t, "POST", "/:id/cpr/sync", authz.ChannelOperate, controller.SyncCPR)
	engine := gin.New()
	SetApiRouter(engine)
	admin := model.User{Username: "cpr-admin", Role: common.RoleRootUser, Setting: `{"channel_notify_enabled":false}`, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&admin).Error)
	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	raw := model.AccessTokenPrefix + suffix
	token := model.UserAccessToken{Name: "cpr", TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
	require.NoError(t, token.SetScopes([]string{"channel:read", "channel:operate"}))
	require.NoError(t, model.CreateUserAccessToken(admin.Id, &token, service.AccessTokenMaxPerUser))
	request := func(method, path string, code int, out any) {
		t.Helper()
		r := httptest.NewRequest(method, "/api/channel"+path, nil)
		r.Header.Set("Authorization", "Bearer "+raw)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, r)
		require.Equal(t, code, rec.Code, rec.Body.String())
		require.NotContains(t, rec.Body.String(), "private-admin-fixture")
		require.NotContains(t, rec.Body.String(), "client-key-secret")
		require.NotContains(t, rec.Body.String(), "bad-key-secret")
		var envelope struct {
			Success bool
			Data    common.RawMessage
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &envelope))
		require.Equal(t, code == 200, envelope.Success, rec.Body.String())
		if out != nil {
			require.NoError(t, common.Unmarshal(envelope.Data, out))
		}
	}
	t.Cleanup(service.ConfigureCPRTelemetry)
	t.Setenv("CPR_ADMIN_BASE_URL", "")
	t.Setenv("CPR_ADMIN_API_KEY", "private-admin-fixture")
	t.Setenv("CPR_SYNC_AUTO_LINKAGE", "true")
	t.Setenv("CPR_SYNC_INTERVAL_SECONDS", "10")
	service.ConfigureCPRTelemetry()
	var runtime service.CPRStatus
	request("GET", "/cpr/status", 200, &runtime)
	assert.False(t, runtime.Configured)
	request("POST", "/cpr/sync", 400, nil)
	t.Setenv("CPR_ADMIN_BASE_URL", "http://cpr.test")
	service.ConfigureCPRTelemetry()
	request("GET", "/cpr/status", 200, &runtime)
	assert.True(t, runtime.AutoLinkage)
	assert.Equal(t, 30, runtime.IntervalSeconds)
	oldTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	state, reason, rules := "quota_exhausted", "null", "[]"
	pausedWindows := "[]"
	limitReached := false
	enabled, fail, ambiguous := true, false, false
	var badState, accountText string
	var pageBasedKeys bool
	var relayRefresh chan struct{}
	http.DefaultTransport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "private-admin-fixture", r.Header.Get("X-Api-Key"))
		switch r.URL.Path {
		case "/api/admin/client-keys":
			assert.Equal(t, "200", r.URL.Query().Get("limit"))
			if pageBasedKeys {
				if r.URL.Query().Get("page") == "" {
					io.WriteString(w, `{"code":200,"data":{"items":[{"prefix":"other-key"}],"page":{"page":1,"totalPages":2}}}`)
					return
				}
				require.Equal(t, "2", r.URL.Query().Get("page"))
			} else if r.URL.Query().Get("cursor") == "" {
				if relayRefresh != nil {
					close(relayRefresh)
					relayRefresh = nil
				}
				io.WriteString(w, `{"code":200,"data":{"items":[{"prefix":"bad-key","groups":[{"id":"invalid"}]}],"nextCursor":"page +/2"}}`)
				return
			} else {
				require.Equal(t, "page +/2", r.URL.Query().Get("cursor"))
			}
			io.WriteString(w, `{"code":200,"data":{"items":[{"prefix":"sk_unique1","groups":[{"id":"grp"}]},{"prefix":"sk","groups":[{"id":"grp"}]},{"prefix":"sk_ambig","groups":[{"id":"grp"}]},{"prefix":"sk_ambiguous","groups":[{"id":"grp"}]}]}}`)
		case "/api/admin/accounts":
			assert.Equal(t, "200", r.URL.Query().Get("pageSize"))
			if r.URL.Query().Get("page") == "1" {
				group := "elsewhere"
				if ambiguous {
					group = "grp"
				}
				bad := ""
				if badState != "" {
					bad = fmt.Sprintf(`{"id":"bad","groups":[{"id":"invalid"}],%s},`, badState)
				}
				fmt.Fprintf(w, `{"code":200,"data":{"items":[%s{"id":"other","groups":[{"id":"%s"}],"status":"normal","enabled":true}],"page":{"page":1,"totalPages":2}}}`, bad, group)
			} else {
				assert.Equal(t, "2", r.URL.Query().Get("page"))
				fmt.Fprintf(w, `{"code":200,"data":{"items":[{"id":"acct","name":%q,"notes":%q,"email":%q,"errorMessage":%q,"planType":"pro","planTypeDisplay":"Pro","enabled":%t,"status":"%s","errorReason":%s,"groups":[{"id":"grp"}],"outboundProxyId":"proxy","accessTokenExpiresAt":"2026-12-14T15:09:21+08:00","capacity":{"usedSlots":2},"quota":{"credits":{"hasCredits":true,"balance":"25294.8349405000"},"protectionRules":%s,"pausedWindows":%s,"limitReached":%t,"windows":[{"role":"primary","accountWide":true,"windowSeconds":604800,"usedPercent":34,"resetAtDisplay":"2026-12-10 15:26:55"}]}}],"page":{"page":2,"totalPages":2}}}`, accountText, accountText, accountText, accountText, enabled, state, reason, rules, pausedWindows, limitReached)
			}
		case "/api/admin/proxies":
			if fail {
				http.Error(w, "private-admin-fixture", 503)
				return
			}
			io.WriteString(w, `{"code":200,"data":{"items":[{"id":"proxy","name":"DE01"}]}}`)
		default:
			t.Fatalf("unexpected endpoint %s", r.URL.Path)
		}
	})
	on, off := 1, 0
	cprURL := "http://cpr.test/v1"
	channels := []model.Channel{
		{Name: "matched", BaseURL: &cprURL, Models: "codex", Group: "default", Key: " sk_unique1client-key-secret ", AutoBan: &on, OtherInfo: `{"keep":7,"large":9007199254740993}`},
		{Name: "manual", Key: "sk_unique1-x", Status: common.ChannelStatusManuallyDisabled, AutoBan: &on},
		{Name: "opt-out", Key: "sk_unique1-y", AutoBan: &off},
		{Name: "DeepSeek", Key: "sk_other", AutoBan: &on},
		{Name: "unmapped host", BaseURL: &cprURL, Key: "x", AutoBan: &on},
		{Name: "ambiguous prefix", Key: "sk_ambiguous-x", AutoBan: &on},
	}
	require.NoError(t, model.DB.Create(&channels).Error)
	id := channels[0].Id
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: "codex", ChannelId: id, Enabled: true}).Error)
	abilityEnabled := func() bool {
		var ability model.Ability
		require.NoError(t, model.DB.Where("channel_id = ?", id).First(&ability).Error)
		return ability.Enabled
	}
	now := time.Now().Unix()
	for _, log := range []model.Log{
		{ChannelId: id, Type: model.LogTypeConsume, CreatedAt: now},
		{ChannelId: id, Type: model.LogTypeError, Content: "OVERLOADED", CreatedAt: now},
		{ChannelId: id, Type: model.LogTypeError, Other: "pre_output_overload", CreatedAt: now},
		{ChannelId: id, Type: model.LogTypeError, Other: "preXoutputYoverload", CreatedAt: now},
		{ChannelId: id, Type: model.LogTypeError, Content: "overloaded", CreatedAt: now - 3601},
	} {
		require.NoError(t, db.Create(&log).Error)
	}
	var summary service.CPRSyncSummary
	fail = true
	request("POST", "/cpr/sync", 502, &summary)
	first, err := model.GetChannelById(id, false)
	require.NoError(t, err)
	assert.Nil(t, first.GetCPRTelemetry())
	assert.Equal(t, common.ChannelStatusEnabled, first.Status)
	fail = false
	request("POST", "/cpr/sync", 200, &summary)
	assert.Equal(t, 3, summary.Synced)
	assert.Equal(t, 2, summary.Unmatched)
	assert.Equal(t, 1, summary.AutoDisabled)
	get := func(i int) *model.Channel {
		t.Helper()
		ch, err := model.GetChannelById(channels[i].Id, false)
		require.NoError(t, err)
		return ch
	}
	ch := get(0)
	telemetry := ch.GetCPRTelemetry()
	require.NotNil(t, telemetry)
	assert.Equal(t, "acct", telemetry.AccountID)
	assert.Equal(t, "DE01", telemetry.ProxyName)
	assert.Equal(t, "25294.8349405000", telemetry.CreditsBalance)
	assert.True(t, telemetry.HasCredits)
	assert.Equal(t, 2, telemetry.InFlight)
	assert.Equal(t, time.Date(2026, 12, 14, 7, 9, 21, 0, time.UTC).Unix(), telemetry.AccessTokenExpiresAt)
	assert.Equal(t, time.Date(2026, 12, 10, 7, 26, 55, 0, time.UTC).Unix(), telemetry.WeeklyResetAt)
	require.NotNil(t, telemetry.WeeklyUsedPercent)
	assert.Equal(t, 34.0, *telemetry.WeeklyUsedPercent)
	assert.EqualValues(t, 3, telemetry.Requests1h)
	assert.EqualValues(t, 2, telemetry.Overload1h)
	require.NotNil(t, telemetry.OverloadRate1h)
	assert.Equal(t, 66.7, *telemetry.OverloadRate1h)
	assert.Nil(t, get(1).GetCPRTelemetry().OverloadRate1h)
	detail := ch.GetBalanceDetail()
	require.Len(t, detail.Windows, 1)
	assert.Equal(t, "周额度", detail.Windows[0].Name["zh"])
	assert.Equal(t, telemetry.WeeklyResetAt, detail.Windows[0].ResetAt)
	assert.NotEmpty(t, detail.Error)
	assert.Equal(t, summary.SyncedAt, ch.BalanceUpdatedTime)
	assert.Equal(t, 7., ch.GetOtherInfo()["keep"])
	assert.Contains(t, ch.OtherInfo, "9007199254740993")
	patch := model.Channel{Id: id, OtherInfo: `{"cpr_telemetry":{"status":"forged"},"balance_detail":{},"edited":true}`}
	require.NoError(t, patch.Update())
	afterEdit := get(0)
	assert.Equal(t, telemetry, afterEdit.GetCPRTelemetry())
	assert.Equal(t, detail, afterEdit.GetBalanceDetail())
	assert.Equal(t, true, afterEdit.GetOtherInfo()["edited"])

	assert.False(t, abilityEnabled())
	assert.Equal(t, common.ChannelStatusAutoDisabled, ch.Status)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, get(1).Status)
	assert.Equal(t, common.ChannelStatusEnabled, get(2).Status)
	for _, i := range []int{3, 4, 5} {
		assert.Nil(t, get(i).GetCPRTelemetry())
	}
	path := fmt.Sprintf("/%d/cpr/sync", id)
	state = "normal"
	fail = true
	request("POST", path, 502, nil)
	assert.Equal(t, common.ChannelStatusAutoDisabled, get(0).Status)
	request("GET", "/cpr/status", 200, &runtime)
	assert.Contains(t, runtime.LastError, "proxies")
	fail = false
	var response struct {
		ChannelID int `json:"channel_id"`
		Status    int
		Telemetry model.ChannelCPRTelemetry  `json:"cpr_telemetry"`
		Detail    model.ChannelBalanceDetail `json:"balance_detail"`
	}
	pageBasedKeys = true
	request("POST", path, 200, &response)
	pageBasedKeys = false
	assert.Equal(t, id, response.ChannelID)
	assert.Equal(t, common.ChannelStatusEnabled, response.Status)
	assert.Equal(t, "normal", response.Telemetry.Status)
	assert.Empty(t, response.Detail.Error)
	assert.True(t, abilityEnabled())
	assert.Equal(t, "CPR account recovered", get(0).GetOtherInfo()["status_reason"])
	request("GET", "/cpr/status", 200, &runtime)
	assert.Empty(t, runtime.LastError)
	assert.Equal(t, response.Telemetry.SyncedAt, runtime.LastSyncedAt)
	state, pausedWindows = "quota_paused", `["codex:604800s"]`
	request("POST", "/cpr/sync", http.StatusOK, &summary)
	assert.Equal(t, 1, summary.AutoDisabled)
	paused := get(0)
	require.NotNil(t, paused.GetCPRTelemetry())
	assert.Equal(t, "quota_paused", paused.GetCPRTelemetry().Status)
	assert.False(t, paused.GetCPRTelemetry().LimitReached)
	assert.Equal(t, common.ChannelStatusAutoDisabled, paused.Status)
	assert.Equal(t, "CPR account quota_paused", paused.GetOtherInfo()["status_reason"])
	assert.Equal(t, "CPR account quota_paused", paused.GetBalanceDetail().Error)
	assert.False(t, abilityEnabled())

	state, reason = "normal", `"access_token_expired"`
	request("POST", path, http.StatusOK, &response)
	assert.Equal(t, "quota_paused", response.Telemetry.Status, "a paused window takes precedence over an error reason")
	limitReached = true
	request("POST", path, http.StatusOK, &response)
	assert.Equal(t, "quota_exhausted", response.Telemetry.Status)
	enabled = false
	request("POST", path, http.StatusOK, &response)
	assert.Equal(t, "disabled", response.Telemetry.Status)

	enabled, limitReached, pausedWindows, reason = true, false, "[]", "null"
	request("POST", "/cpr/sync", http.StatusOK, &summary)
	assert.Equal(t, 1, summary.AutoEnabled)
	assert.Equal(t, "normal", get(0).GetCPRTelemetry().Status)
	assert.Equal(t, common.ChannelStatusEnabled, get(0).Status)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, get(1).Status)
	assert.True(t, abilityEnabled())
	rules = `["rule"]`
	request("POST", path, 200, &response)
	assert.Equal(t, "protected", response.Telemetry.Status)
	assert.Equal(t, common.ChannelStatusEnabled, response.Status)
	reason = `"access_token_expired"`
	request("POST", path, 200, &response)
	assert.Equal(t, "error", response.Telemetry.Status)
	assert.Equal(t, "access_token_expired", response.Telemetry.ErrorReason)
	assert.Equal(t, common.ChannelStatusAutoDisabled, response.Status)
	// A manual disable arriving after matching must win at the database write.
	stale, err := model.GetChannelById(id, true)
	require.NoError(t, err)
	stale.CPRTelemetry = stale.GetCPRTelemetry()
	require.True(t, model.UpdateChannelStatus(id, "", common.ChannelStatusManuallyDisabled, "manual"))
	changed, err := model.UpdateCPRChannelStatus(stale, common.ChannelStatusEnabled, "CPR account recovered")
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, get(0).Status)
	require.True(t, model.UpdateChannelStatus(id, "", common.ChannelStatusEnabled, "manual"))
	enabled = false
	request("POST", path, 200, &response)
	assert.Equal(t, "disabled", response.Telemetry.Status)
	enabled = true
	reason = "null"
	rules = "[]"
	ambiguous = true
	request("POST", path, 404, nil)
	assert.Equal(t, common.ChannelStatusAutoDisabled, get(0).Status)
	ambiguous = false
	request("POST", "/cpr/sync", 200, &summary)
	assert.Equal(t, 1, summary.AutoEnabled)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, get(1).Status)
	// A no-eligible-account 503 triggers a confirmed sync before the next
	// scheduled run. A subsequent manual sync observes no transition.
	state, pausedWindows = "quota_paused", `["codex:604800s"]`
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	oldErrorLog := constant.ErrorLogEnabled
	t.Cleanup(func() { constant.ErrorLogEnabled = oldErrorLog })
	constant.ErrorLogEnabled = false
	refreshed := make(chan struct{})
	relayRefresh = refreshed
	signal := service.RelayHTTPError(ctx, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeResponses}, &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Body: io.NopCloser(strings.NewReader(
			`{"error":{"type":"service_unavailable_error","message":"The gateway found no eligible account for this request."}}`,
		)),
	})
	service.ProcessChannelError(ctx, types.ChannelError{ChannelId: id, AutoBan: true}, signal, nil)
	select {
	case <-refreshed:
	case <-time.After(5 * time.Second):
		t.Fatal("quota error did not start CPR refresh")
	}
	request("POST", "/cpr/sync", 200, &summary)
	assert.Zero(t, summary.AutoDisabled)
	assert.Equal(t, common.ChannelStatusAutoDisabled, get(0).Status)
	state, pausedWindows = "normal", "[]"
	request("POST", path, 200, &response)
	t.Setenv("CPR_SYNC_AUTO_LINKAGE", "false")
	service.ConfigureCPRTelemetry()
	state = "error"
	request("POST", path, 200, &response)
	assert.Equal(t, "error", response.Telemetry.Status)
	assert.Equal(t, common.ChannelStatusEnabled, response.Status)
	// The same account can be valid for multiple keys. Exercise a targeted
	// refresh so both forms of this channel's credential appear in every field.
	accountText = "private-admin-fixture|sk_unique1client-key-secret|" + channels[0].Key
	reason = fmt.Sprintf("%q", accountText)
	request("POST", path, 200, &response)
	for _, field := range []string{response.Telemetry.AccountName, response.Telemetry.AccountNotes,
		response.Telemetry.AccountEmail, response.Telemetry.ErrorMessage, response.Telemetry.ErrorReason} {
		assert.Equal(t, "[redacted]|[redacted]|[redacted]", field)
	}
	assert.NotContains(t, get(0).OtherInfo, "private-admin-fixture")
	assert.NotContains(t, get(0).OtherInfo, "client-key-secret")
	accountText, reason = "", "null"
	bad := model.Channel{Name: "bad state", Key: "bad-key-secret", BaseURL: &cprURL}
	require.NoError(t, model.DB.Create(&bad).Error)
	for _, invalid := range []string{`"status":"paused: private-admin-fixture bad-key-secret","enabled":true`, `"status":"normal"`} {
		badState = invalid
		request("POST", "/cpr/sync", 200, &summary)
		assert.Equal(t, 3, summary.Synced)
		assert.Equal(t, []string{fmt.Sprintf("invalid CPR account state for channel %d", bad.Id)}, summary.Errors)
		request("POST", fmt.Sprintf("/%d/cpr/sync", bad.Id), 502, nil)
	}
	ambiguous = true
	fail = true
	request("POST", "/cpr/sync", 502, nil)
	require.NotNil(t, get(0).GetCPRTelemetry())
	badState, fail = "", false
	request("POST", "/cpr/sync", 200, &summary)
	assert.Nil(t, get(0).GetCPRTelemetry())
	assert.Nil(t, get(0).GetBalanceDetail())
	assert.Equal(t, true, get(0).GetOtherInfo()["edited"])
	// A separate balance query can supersede the CPR balance before unlinking.
	ambiguous = false
	request("POST", path, 200, &response)
	_, err = model.UpdateChannelBalanceDetail(id, func(*model.ChannelBalanceDetail) (*model.ChannelBalanceDetail, *float64) {
		return &model.ChannelBalanceDetail{Error: "independent balance query"}, nil
	})
	require.NoError(t, err)
	ambiguous = true
	request("POST", "/cpr/sync", 200, &summary)
	assert.Nil(t, get(0).GetCPRTelemetry())
	require.NotNil(t, get(0).GetBalanceDetail())
	assert.Equal(t, "independent balance query", get(0).GetBalanceDetail().Error)

	ambiguous = false
	request("POST", path, 200, &response)
	unchanged := model.Channel{Id: id, Name: "renamed"}
	require.NoError(t, unchanged.Update())
	require.NotNil(t, get(0).GetCPRTelemetry())
	rotated, err := model.UpdateChannelLocked(id, func(c *model.Channel) error { c.Key = "sk_unique1-rotated"; return nil })
	require.NoError(t, err)
	assert.Nil(t, rotated.GetCPRTelemetry())
	assert.Nil(t, get(0).GetBalanceDetail())
	request("POST", path, 200, &response)
	anotherURL := "http://another.test"
	edited := model.Channel{Id: id, BaseURL: &anotherURL}
	require.NoError(t, edited.Update())
	assert.Nil(t, get(0).GetCPRTelemetry())
	assert.Nil(t, get(0).GetBalanceDetail())
	edited = model.Channel{Id: id, BaseURL: &cprURL}
	require.NoError(t, edited.Update())
	request("POST", path, 200, &response)
	edited = model.Channel{Id: id, ChannelInfo: model.ChannelInfo{IsMultiKey: true}}
	require.NoError(t, edited.Update())
	assert.Nil(t, get(0).GetCPRTelemetry())
	assert.Nil(t, get(0).GetBalanceDetail())

}

func TestCPRScheduleDutyAndPoolAutoLinkage(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.SystemTask{}, &model.UserAccessToken{}, &model.Option{}))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	oldLogDB := model.LOG_DB
	model.LOG_DB = db
	t.Cleanup(func() {
		model.LOG_DB = oldLogDB
		conn, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, conn.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.AuditLog{}))

	t.Cleanup(service.ConfigureCPRTelemetry)
	t.Setenv("CPR_ADMIN_BASE_URL", "http://cpr-sched.test")
	t.Setenv("CPR_ADMIN_API_KEY", "sched-admin-key")
	t.Setenv("CPR_SYNC_AUTO_LINKAGE", "true")
	service.ConfigureCPRTelemetry()

	oldTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = oldTransport })

	nurseryDuty := "offDuty"
	vip1Duty := "onDuty"
	vip2Duty := "offDuty"
	http.DefaultTransport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/admin/client-keys":
			io.WriteString(w, `{"code":200,"data":{"items":[
				{"prefix":"sk_nursery1","groups":[{"id":"grp_nursery"}]},
				{"prefix":"sk_vippool1","groups":[{"id":"grp_vip"}]}
			]}}`)
		case "/api/admin/accounts":
			fmt.Fprintf(w, `{"code":200,"data":{"items":[
				{"id":"acct_n1","name":"wangzhurui","enabled":true,"status":"normal","scheduleDuty":%q,"groups":[{"id":"grp_nursery"}],"outboundProxyId":"p1","capacity":{"usedSlots":0},"quota":{"limitReached":false,"pausedWindows":[]}},
				{"id":"acct_v1","name":"zhangxiaodan","enabled":true,"status":"normal","scheduleDuty":%q,"groups":[{"id":"grp_vip"}],"outboundProxyId":"p1","capacity":{"usedSlots":0},"quota":{"limitReached":false,"pausedWindows":[]}},
				{"id":"acct_v2","name":"taolan","enabled":true,"status":"normal","scheduleDuty":%q,"groups":[{"id":"grp_vip"}],"outboundProxyId":"p1","capacity":{"usedSlots":0},"quota":{"limitReached":false,"pausedWindows":[]}}
			],"page":{"page":1,"totalPages":1}}}`, nurseryDuty, vip1Duty, vip2Duty)
		case "/api/admin/proxies":
			io.WriteString(w, `{"code":200,"data":{"items":[{"id":"p1","name":"US01"}]}}`)
		default:
			t.Fatalf("unexpected endpoint %s", r.URL.Path)
		}
	})

	on := 1
	cprURL := "http://cpr-sched.test"
	chNursery := model.Channel{Name: "nursery", BaseURL: &cprURL, Models: "gpt-6.2-sol", Group: "g1", Key: "sk_nursery1-secret", AutoBan: &on, Status: common.ChannelStatusEnabled}
	chVIP := model.Channel{Name: "vip-pool", BaseURL: &cprURL, Models: "gpt-6.2-sol", Group: "g2", Key: "sk_vippool1-secret", AutoBan: &on, Status: common.ChannelStatusEnabled}
	chVIPManual := model.Channel{Name: "vip-manual", BaseURL: &cprURL, Models: "gpt-6.2-sol", Group: "g2", Key: "sk_vippool1-manual", AutoBan: &on, Status: common.ChannelStatusManuallyDisabled}
	require.NoError(t, model.DB.Create(&chNursery).Error)
	require.NoError(t, model.DB.Create(&chVIP).Error)
	require.NoError(t, model.DB.Create(&chVIPManual).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "g1", Model: "gpt-6.2-sol", ChannelId: chNursery.Id, Enabled: true}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "g2", Model: "gpt-6.2-sol", ChannelId: chVIP.Id, Enabled: true}).Error)

	get := func(id int) *model.Channel {
		ch, err := model.GetChannelById(id, false)
		require.NoError(t, err)
		return ch
	}

	// 1. Nursery offDuty -> auto-disabled; VIP has 1 onDuty + 1 offDuty -> stays enabled.
	summary, err := service.SyncCPRTelemetry(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.AutoDisabled)
	assert.Equal(t, 0, summary.AutoEnabled)
	n := get(chNursery.Id)
	assert.Equal(t, common.ChannelStatusAutoDisabled, n.Status)
	require.NotNil(t, n.GetCPRTelemetry())
	assert.Equal(t, "off_duty", n.GetCPRTelemetry().Status)
	assert.Equal(t, "offDuty", n.GetCPRTelemetry().ScheduleDuty)
	assert.Equal(t, "CPR account off_duty", n.GetOtherInfo()["status_reason"])
	assert.Equal(t, common.ChannelStatusEnabled, get(chVIP.Id).Status)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, get(chVIPManual.Id).Status)

	// 2. Both VIP accounts go offDuty -> VIP pool auto-disabled; Nursery returns onDuty -> auto-enabled.
	nurseryDuty = "onDuty"
	vip1Duty = "offDuty"
	summary, err = service.SyncCPRTelemetry(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.AutoEnabled)
	assert.Equal(t, 1, summary.AutoDisabled)
	n = get(chNursery.Id)
	assert.Equal(t, common.ChannelStatusEnabled, n.Status)
	assert.Equal(t, "normal", n.GetCPRTelemetry().Status)
	v := get(chVIP.Id)
	assert.Equal(t, common.ChannelStatusAutoDisabled, v.Status)
	assert.Equal(t, "CPR pool has no available accounts", v.GetOtherInfo()["status_reason"])
	assert.Equal(t, common.ChannelStatusManuallyDisabled, get(chVIPManual.Id).Status)

	// 3. One VIP account returns onDuty -> VIP pool auto-enabled, manual stays disabled.
	vip2Duty = "onDuty"
	summary, err = service.SyncCPRTelemetry(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.AutoEnabled)
	assert.Equal(t, common.ChannelStatusEnabled, get(chVIP.Id).Status)
	assert.Equal(t, "CPR pool recovered", get(chVIP.Id).GetOtherInfo()["status_reason"])
	assert.Equal(t, common.ChannelStatusManuallyDisabled, get(chVIPManual.Id).Status)
}
