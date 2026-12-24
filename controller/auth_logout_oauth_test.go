package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAuthLogoutOAuthTest(t *testing.T, logoutEndpoint string) (*model.User, *model.CustomOAuthProvider) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB := model.DB
	prevRedis := common.RedisEnabled
	prevServerAddr := system_setting.ServerAddress

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.CustomOAuthProvider{},
	))
	model.DB = db
	common.RedisEnabled = false
	system_setting.ServerAddress = "https://ai.2ray.wang"

	user := &model.User{
		Username:    "wangzhurui",
		DisplayName: "王祝瑞",
		Email:       "wangzhurui@hisilicon.com",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)

	providerCfg := &model.CustomOAuthProvider{
		Name:                  "华为 UniPortal",
		Slug:                  "uniportal-logout-test",
		Enabled:               true,
		ClientId:              "SHHS-AI",
		ClientSecret:          "secret-value",
		AuthorizationEndpoint: "https://uniportal.huawei.com/saaslogin1/oauth2/v3/authorize",
		TokenEndpoint:         "https://uniportal.huawei.com/saaslogin1/oauth2/v3/token",
		UserInfoEndpoint:      "https://uniportal.huawei.com/saaslogin1/oauth2/userinfo",
		LogoutEndpoint:        logoutEndpoint,
		Scopes:                "openid email",
	}
	oauth.RegisterCustom(providerCfg.Slug, oauth.NewGenericOAuthProvider(providerCfg))

	t.Cleanup(func() {
		oauth.UnregisterCustomProvider(providerCfg.Slug)
		model.DB = prevDB
		common.RedisEnabled = prevRedis
		system_setting.ServerAddress = prevServerAddr
	})
	return user, providerCfg
}

func TestAuthLogoutReturnsIdPRedirectForCustomOAuthSession(t *testing.T) {
	user, cfg := setupAuthLogoutOAuthTest(
		t,
		"https://uniportal.huawei.com/saaslogin1/oauth2/logout?clientId={client_id}&redirect={redirect}",
	)
	bundle, err := service.CreateLoginSession(user.Id, "oauth:"+cfg.Slug, "127.0.0.1", "TestAgent")
	require.NoError(t, err)

	router := gin.New()
	router.POST("/api/user/auth/logout", AuthLogout)

	req := httptest.NewRequest(http.MethodPost, "/api/user/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+bundle.AccessToken)
	req.Header.Set("X-Auth-Session", bundle.Session.SID)
	req.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: bundle.RefreshToken})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			RevokedSID        string `json:"revoked_sid"`
			CookieCleared     bool   `json:"cookie_cleared"`
			LogoutRedirectURL string `json:"logout_redirect_url"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.Equal(t, bundle.Session.SID, resp.Data.RevokedSID)
	assert.True(t, resp.Data.CookieCleared)
	assert.Equal(
		t,
		"https://uniportal.huawei.com/saaslogin1/oauth2/logout?clientId=SHHS-AI&redirect=https%3A%2F%2Fai.2ray.wang%2Fsign-in",
		resp.Data.LogoutRedirectURL,
	)

	// Session must already be revoked in DB before returning the redirect URL.
	session, err := model.GetUserSessionBySID(bundle.Session.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusRevoked, session.Status)
}

func TestAuthLogoutOmitsIdPRedirectForPasswordSession(t *testing.T) {
	user, _ := setupAuthLogoutOAuthTest(
		t,
		"https://uniportal.huawei.com/saaslogin1/oauth2/logout?clientId={client_id}&redirect={redirect}",
	)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "TestAgent")
	require.NoError(t, err)

	router := gin.New()
	router.POST("/api/user/auth/logout", AuthLogout)

	req := httptest.NewRequest(http.MethodPost, "/api/user/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+bundle.AccessToken)
	req.Header.Set("X-Auth-Session", bundle.Session.SID)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.NotContains(t, resp.Data, "logout_redirect_url")
}

func TestAuthLogoutReturnsIdPRedirectForRefreshCookieOnlyOAuthSession(t *testing.T) {
	user, cfg := setupAuthLogoutOAuthTest(
		t,
		"https://uniportal.huawei.com/saaslogin1/oauth2/logout",
	)
	bundle, err := service.CreateLoginSession(user.Id, "oauth:"+cfg.Slug, "127.0.0.1", "TestAgent")
	require.NoError(t, err)

	router := gin.New()
	router.POST("/api/user/auth/logout", AuthLogout)

	req := httptest.NewRequest(http.MethodPost, "/api/user/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: bundle.RefreshToken})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			LogoutRedirectURL string `json:"logout_redirect_url"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.True(t, resp.Success)
	assert.Equal(
		t,
		"https://uniportal.huawei.com/saaslogin1/oauth2/logout?clientId=SHHS-AI&redirect=https%3A%2F%2Fai.2ray.wang%2Fsign-in",
		resp.Data.LogoutRedirectURL,
	)

	session, err := model.GetUserSessionBySID(bundle.Session.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusRevoked, session.Status)
}

func TestCustomOAuthLogoutEndpointValidationRejectsNonHTTPS(t *testing.T) {
	_, _ = setupAuthLogoutOAuthTest(t, "")

	bad := &model.CustomOAuthProvider{
		Name:                  "Bad Logout",
		Slug:                  "bad-logout",
		Enabled:               true,
		ClientId:              "cid",
		ClientSecret:          "csec",
		AuthorizationEndpoint: "https://example.com/auth",
		TokenEndpoint:         "https://example.com/token",
		UserInfoEndpoint:      "https://example.com/userinfo",
		LogoutEndpoint:        "http://example.com/logout",
	}
	err := model.CreateCustomOAuthProvider(bad)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "https")

	assert.Equal(t, "", buildCustomOAuthLogoutURL(bad, "https://ai.2ray.wang"))
}
