package router

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestInsightsRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	previousDB, previousLogDB, previousRedis := model.DB, model.LOG_DB, common.RedisEnabled
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, model.LOG_DB, common.RedisEnabled = db, db, false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		assert.NoError(t, pool.Close())
		model.DB, model.LOG_DB, common.RedisEnabled = previousDB, previousLogDB, previousRedis
		common.SetDatabaseTypes(previousMainType, previousLogType)
	})
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.InsightsCostAccount{}, &model.InsightsCostAccountMonth{}, &model.InsightsCostMonthlyUserUsage{}, &model.User{}, &model.InsightsUserModelDaily{}, &model.Log{}, &model.SystemTaskLock{}, &model.UserSession{}, &model.AuditLog{}))
	engine := gin.New()
	SetApiRouter(engine)

	request := func(method, path, token string, body ...string) *httptest.ResponseRecorder {
		t.Helper()
		var payload string
		if len(body) > 0 {
			payload = body[0]
		}
		req := httptest.NewRequest(method, "/api/insights"+path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, req)
		return recorder
	}
	session := func(name string, role int, insights bool) (model.User, string) {
		t.Helper()
		user := model.User{
			Username: name, AffCode: name, Group: "default", Role: role, Status: common.UserStatusEnabled,
			InsightsAccess: insights, AuthVersion: 1,
		}
		require.NoError(t, model.DB.Create(&user).Error)
		bundle, err := service.CreateLoginSession(user.Id, "password", "", "")
		require.NoError(t, err)
		return user, bundle.AccessToken
	}

	member, memberToken := session("insights-member", common.RoleCommonUser, true)
	disabled, disabledToken := session("insights-disabled", common.RoleCommonUser, true)
	_, ordinaryToken := session("insights-ordinary", common.RoleCommonUser, false)
	admin, adminToken := session("insights-admin", common.RoleAdminUser, false)
	unrelated, unrelatedToken := session("insights-unrelated", common.RoleCommonUser, true)
	require.NoError(t, model.DB.Model(&disabled).Update("status", common.UserStatusDisabled).Error)
	_, err = model.RevokeAllUserSessions(unrelated.Id, "logout")
	require.NoError(t, err)

	check := func(t *testing.T, token string, readStatus, rollupStatus int) {
		t.Helper()
		for _, path := range []string{"/bootstrap", "/costs?month=2026-08", "/departments/overview?from=2026-07-01&to=2026-08-01", "/departments/details?from=2026-07-01&to=2026-08-01"} {
			response := request(http.MethodGet, path, token)
			assert.Equal(t, readStatus, response.Code, "%s %s", path, response.Body.String())
			assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
		}
		if rollupStatus != http.StatusOK {
			save := request(http.MethodPut, "/admin/costs/accounts/channel:1/months/2026-08", token, "{}")
			assert.Equal(t, rollupStatus, save.Code, save.Body.String())
			stop := request(http.MethodPost, "/admin/costs/accounts/channel:1/stop", token, `{"month":"2026-08"}`)
			assert.Equal(t, rollupStatus, stop.Code, stop.Body.String())
		}
		response := request(http.MethodPost, "/admin/rollup", token)
		assert.Equal(t, rollupStatus, response.Code, response.Body.String())
	}
	for _, tc := range []struct {
		name, token string
		read, write int
	}{
		{"unauthenticated", "", 401, 401},
		{"ordinary", ordinaryToken, 403, 403},
		{"member", memberToken, 200, 403},
		{"disabled", disabledToken, 403, 403},
		{"admin", adminToken, 200, 200},
		{"signed token for revoked session with permission", unrelatedToken, 401, 401},
		{"invalid signature", memberToken + "invalid", 401, 401},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, tc.token, tc.read, tc.write) })
	}

	t.Run("cost mutations and audit", func(t *testing.T) {
		channel := model.Channel{Name: "Cost route", Key: "route-secret"}
		require.NoError(t, db.Create(&channel).Error)
		key := model.InsightsChannelAccountKey(channel.Id)
		base := "/admin/costs/accounts/" + key
		body, err := common.Marshal(service.SaveCostAccountMonthInput{
			ContributorUserID: member.Id, PaymentMethod: "other", ActualCost: new("0.00"),
		})
		require.NoError(t, err)
		for _, invalid := range []string{"unknown:1", "channel:0", "channel:01", "sub2api:-1", "channel:1%2Fextra", "channel:1/extra"} {
			invalidBase := "/admin/costs/accounts/" + invalid
			save := request(http.MethodPut, invalidBase+"/months/2026-08", adminToken, string(body))
			assert.Equal(t, http.StatusBadRequest, save.Code, "%s: %s", invalid, save.Body.String())
			stop := request(http.MethodPost, invalidBase+"/stop", adminToken, `{"month":"2026-08"}`)
			assert.Equal(t, http.StatusBadRequest, stop.Code, "%s: %s", invalid, stop.Body.String())
		}
		save := request(http.MethodPut, base+"/months/2026-08", adminToken, string(body))
		require.Equal(t, http.StatusOK, save.Code, save.Body.String())
		conflict := request(http.MethodPost, base+"/stop", adminToken, `{"month":"2026-06"}`)
		require.Equal(t, http.StatusConflict, conflict.Code, conflict.Body.String())
		stop := request(http.MethodPost, base+"/stop", adminToken, `{"month":"2026-08"}`)
		require.Equal(t, http.StatusOK, stop.Code, stop.Body.String())
		response := request(http.MethodGet, "/costs?month=2026-08", memberToken)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), `"actual_cost":"0.00"`)
		assert.NotContains(t, response.Body.String(), "route-secret")
		var audit []model.AuditLog
		require.NoError(t, db.Where("user_id = ? AND action IN ?", admin.Id, []string{"insights.cost_month_save", "insights.cost_account_stop"}).Order("id").Find(&audit).Error)
		require.Len(t, audit, 2)
		for _, entry := range audit {
			assert.True(t, entry.Success)
			require.NotNil(t, entry.Other.Op)
			paramsJSON, err := common.Marshal(entry.Other.Op.Params)
			require.NoError(t, err)
			var params struct {
				AccountKey string `json:"account_key"`
				Month      string `json:"month"`
			}
			require.NoError(t, common.Unmarshal(paramsJSON, &params))
			assert.Equal(t, key, params.AccountKey)
			assert.Equal(t, "2026-08", params.Month)
		}
	})

	recorder := request(http.MethodGet, "/bootstrap", adminToken)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			IsAdmin     bool   `json:"is_admin"`
			GeneratedAt string `json:"generated_at"`
			Departments []any  `json:"departments"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.True(t, response.Success)
	assert.True(t, response.Data.IsAdmin)
	_, err = time.Parse(time.RFC3339, response.Data.GeneratedAt)
	assert.NoError(t, err)
	require.NotEmpty(t, response.Data.Departments)
	assert.NotContains(t, recorder.Body.String(), "insights-admin")

	for _, path := range []string{
		"/departments/overview?from=2026-07-32",
		"/departments/overview?from=2026-7-01",
		"/departments/overview?from=2026-08-02&to=2026-08-01",
		"/departments/details?granularity=year",
		"/departments/details?to=bad",
		"/departments/overview?from=2019-12-31&to=2020-01-01",
		"/departments/details?from=2020-01-01&to=2023-01-05&granularity=day",
	} {
		recorder := request(http.MethodGet, path, memberToken)
		assert.Equal(t, http.StatusBadRequest, recorder.Code, "%s %s", path, recorder.Body.String())
	}

	t.Run("inclusive date boundaries", func(t *testing.T) {
		response := request(http.MethodGet, "/departments/overview?from=2020-01-01&to=2023-01-04&granularity=day", memberToken)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	})

	t.Run("repeated department identifiers preserve comma", func(t *testing.T) {
		for _, department := range []string{"R&D, Core", "R&D", "Core", "B"} {
			user := model.User{Username: department, AffCode: "dept-" + department, Department: department}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.Create(&model.InsightsUserModelDaily{
				StatDate: "2020-01-01", Source: model.InsightsSourceNewAPI, UserId: user.Id, UsageCount: 1, InputTokens: 10,
			}).Error)
		}
		params := url.Values{
			"from": {"2020-01-01"}, "to": {"2020-01-01"},
			"departments": {" R&D, Core ", "B"},
		}
		recorder := request(http.MethodGet, "/departments/details?"+params.Encode(), memberToken)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var response struct {
			Success bool                              `json:"success"`
			Data    service.InsightsDepartmentDetails `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		require.True(t, response.Success)
		got := make([]string, 0, len(response.Data.DepartmentPareto))
		for _, row := range response.Data.DepartmentPareto {
			got = append(got, row.ID)
		}
		assert.ElementsMatch(t, []string{"R&D, Core", "B"}, got)
	})

	// A still-valid session must be denied as soon as the new flag is visible.
	require.NoError(t, model.DB.Model(&member).UpdateColumn("insights_access", false).Error)
	t.Run("live denial before session revocation", func(t *testing.T) { check(t, memberToken, 403, 403) })
	require.NoError(t, model.DB.Model(&member).UpdateColumn("insights_access", true).Error)

	// Exercise the same version bump, session revocation and cache publication
	// as the admin edit. The old dashboard credential must lose access immediately.
	revoked := false
	require.NoError(t, model.DB.Transaction(func(tx *gorm.DB) error {
		return member.EditWithTx(tx, false, model.AdminUserAttributes{InsightsAccess: &revoked})
	}))
	_, err = model.RevokeAllUserSessions(member.Id, "admin_user_update")
	require.NoError(t, err)
	require.NoError(t, model.PublishUserAuthCache(member.Id))
	t.Run("revoked", func(t *testing.T) { check(t, memberToken, 403, 403) })
}

func TestInsightsReadAuthLookupFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		_ = pool.Close()
		model.DB = previousDB
	})
	require.NoError(t, db.AutoMigrate(&model.User{}))

	engine := gin.New()
	engine.GET("/", func(c *gin.Context) {
		c.Set("id", 1)
		c.Next()
	}, middleware.InsightsReadAuth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusForbidden, recorder.Code)

	require.NoError(t, pool.Close())
	recorder = httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.NotContains(t, recorder.Body.String(), "database is closed")
}
