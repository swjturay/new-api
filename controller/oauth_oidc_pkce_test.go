package controller

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupCustomOIDCPKCETest(t *testing.T, userInfoHandler func(r *http.Request) (int, map[string]any)) (*httptest.Server, *model.CustomOAuthProvider, *string) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB := model.DB
	prevRedis := common.RedisEnabled
	prevReg := common.RegisterEnabled
	prevRestrict := common.EmailDomainRestrictionEnabled
	prevWhitelist := append([]string(nil), common.EmailDomainWhitelist...)
	prevServerAddr := system_setting.ServerAddress
	prevPlans := setting.GetDefaultRegisterSubscriptionPlanIDs()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserOAuthBinding{},
		&model.CustomOAuthProvider{},
		&model.AuthFlow{},
		&model.UserSession{},
		&model.TwoFA{},
		&model.PasskeyCredential{},
		&model.Log{},
		&model.Option{},
		&model.SubscriptionPlan{},
		&model.UserSubscription{},
	))
	model.DB = db
	common.RedisEnabled = false
	common.RegisterEnabled = true
	common.EmailDomainRestrictionEnabled = true
	common.EmailDomainWhitelist = []string{"huawei.com", "hisilicon.com", "h-partners.com"}
	system_setting.ServerAddress = "https://ai.2ray.wang"

	var lastCodeVerifier string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			require.NoError(t, r.ParseForm())
			assert.Equal(t, "authorization_code", r.Form.Get("grant_type"))
			assert.Equal(t, "SHHS-AI", r.Form.Get("client_id"))
			assert.Equal(t, "test-secret-1234567890", r.Form.Get("client_secret"))
			assert.Equal(t, "https://ai.2ray.wang/oauth/uniportal", r.Form.Get("redirect_uri"))
			assert.LessOrEqual(t, len(r.Form), 7)
			lastCodeVerifier = r.Form.Get("code_verifier")
			// UniPortal returns expires_in as a JSON string ("1800").
			_, _ = w.Write([]byte(`{"access_token":"up-access-token","token_type":"Bearer","expires_in":"1800","id_token":"dummy.jwt.token"}`))
		case "/userinfo":
			assert.Equal(t, "Bearer up-access-token", r.Header.Get("Authorization"))
			status, payload := userInfoHandler(r)
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	providerCfg := &model.CustomOAuthProvider{
		Id:                    99,
		Name:                  "华为 UniPortal",
		Slug:                  "uniportal",
		Enabled:               true,
		ClientId:              "SHHS-AI",
		ClientSecret:          "test-secret-1234567890",
		AuthorizationEndpoint: "https://uniportal.huawei.com/saaslogin1/oauth2/v3/authorize",
		TokenEndpoint:         upstream.URL + "/token",
		UserInfoEndpoint:      upstream.URL + "/userinfo",
		Scopes:                "openid email",
		UserIdField:           "sub",
		UsernameField:         "",
		DisplayNameField:      "",
		EmailField:            "email",
		AuthStyle:             oauth.AuthStyleInParams,
		AccessPolicy:          `{"logic":"and","conditions":[{"field":"account_type","op":"eq","value":"personal"}]}`,
		AccessDeniedMessage:   "仅支持华为个人账号登录",
	}
	oauth.RegisterCustom("uniportal", oauth.NewGenericOAuthProvider(providerCfg))

	t.Cleanup(func() {
		upstream.Close()
		oauth.Unregister("uniportal")
		model.DB = prevDB
		common.RedisEnabled = prevRedis
		common.RegisterEnabled = prevReg
		common.EmailDomainRestrictionEnabled = prevRestrict
		common.EmailDomainWhitelist = prevWhitelist
		system_setting.ServerAddress = prevServerAddr
		setting.SetDefaultRegisterSubscriptionPlanIDs(prevPlans)
	})

	return upstream, providerCfg, &lastCodeVerifier
}

func startCustomOIDCFlow(t *testing.T, slug string) (string, *url.URL) {
	t.Helper()
	router := gin.New()
	router.POST("/api/oauth/state", GenerateOAuthCode)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/state", strings.NewReader(`{"provider":"`+slug+`","intent":"login"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var body struct {
		Success bool `json:"success"`
		Data    struct {
			FlowToken        string `json:"flow_token"`
			AuthorizationURL string `json:"authorization_url"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.NotEmpty(t, body.Data.FlowToken)
	require.NotEmpty(t, body.Data.AuthorizationURL)

	parsed, err := url.Parse(body.Data.AuthorizationURL)
	require.NoError(t, err)
	return body.Data.FlowToken, parsed
}

func executeOAuthCallback(t *testing.T, slug, state, code string) (int, map[string]any) {
	t.Helper()
	router := gin.New()
	router.GET("/api/oauth/:provider", HandleOAuth)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/oauth/"+slug+"?state="+url.QueryEscape(state)+"&code="+url.QueryEscape(code), nil)
	router.ServeHTTP(rec, req)

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return rec.Code, body
}

func TestCustomOIDCPKCEAuthorizeParamsAndFullLoginFlows(t *testing.T) {
	var currentUserInfo map[string]any
	_, providerCfg, lastVerifier := setupCustomOIDCPKCETest(t, func(r *http.Request) (int, map[string]any) {
		return http.StatusOK, currentUserInfo
	})

	// Seed default registration plan and payment compliance so new OAuth users get default subscription.
	plan := model.SubscriptionPlan{
		Title:        "Default Plan",
		TotalAmount:  1000,
		DurationUnit: "month",
		DurationValue: 1,
		Enabled:      true,
	}
	require.NoError(t, model.DB.Create(&plan).Error)
	setting.SetDefaultRegisterSubscriptionPlanIDs([]int{plan.Id})
	confirmPaymentComplianceForTest(t)

	// 1. Verify authorize URL has exactly 8 params, S256 PKCE, and unique nonce per flow.
	state1, authURL1 := startCustomOIDCFlow(t, "uniportal")
	state2, authURL2 := startCustomOIDCFlow(t, "uniportal")
	q1 := authURL1.Query()
	assert.Len(t, q1, 8)
	assert.Equal(t, "code", q1.Get("response_type"))
	assert.Equal(t, "SHHS-AI", q1.Get("client_id"))
	assert.Equal(t, "https://ai.2ray.wang/oauth/uniportal", q1.Get("redirect_uri"))
	assert.Equal(t, "openid email", q1.Get("scope"))
	assert.Equal(t, state1, q1.Get("state"))
	assert.Equal(t, "S256", q1.Get("code_challenge_method"))
	assert.NotEmpty(t, q1.Get("code_challenge"))
	assert.NotEmpty(t, q1.Get("nonce"))
	assert.NotEqual(t, q1.Get("nonce"), authURL2.Query().Get("nonce"))
	_ = state2

	// 2. Existing user matched by email -> auto-binds sub without changing existing username.
	existing := model.User{
		Username:    "wangzhurui",
		DisplayName: "wangzhurui",
		Email:       "wangzhurui@hisilicon.com",
		Password:    "hashed-unused",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "ex01",
		AuthVersion: 1,
	}
	require.NoError(t, model.DB.Create(&existing).Error)

	currentUserInfo = map[string]any{
		"sub":              "uuid~existing-sub-1",
		"email":            "WangZhuRui@hisilicon.com",
		"phone_number":     "50000039512",
		"uid":              "w00980656",
		"name":             "汪竹瑞",
		"account_type":     "personal",
		"account_category": "corper",
		"employee_number":  "00980656",
	}
	statusCode, body := executeOAuthCallback(t, "uniportal", state1, "code-existing")
	require.Equal(t, http.StatusOK, statusCode)
	require.Equal(t, true, body["success"], body)

	// Verify PKCE verifier matched the challenge in authURL1.
	sum := sha256.Sum256([]byte(*lastVerifier))
	expectedChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	assert.Equal(t, q1.Get("code_challenge"), expectedChallenge)

	// Verify binding created on existing user and no duplicate user was created.
	var userCount int64
	require.NoError(t, model.DB.Model(&model.User{}).Count(&userCount).Error)
	assert.EqualValues(t, 1, userCount)
	binding, err := model.GetUserOAuthBinding(existing.Id, providerCfg.Id)
	require.NoError(t, err)
	assert.Equal(t, "uuid~existing-sub-1", binding.ProviderUserId)

	// 3. New user -> username & display_name derived from email prefix, email bound, default subscription granted,
	//    and privacy: real name / phone / uid not stored.
	stateNew, _ := startCustomOIDCFlow(t, "uniportal")
	currentUserInfo = map[string]any{
		"sub":              "uuid~new-sub-2",
		"email":            "NewColleague@huawei.com",
		"phone_number":     "13800000000",
		"uid":              "n00123456",
		"name":             "张三",
		"account_type":     "personal",
		"employee_number":  "00123456",
	}
	statusCode, body = executeOAuthCallback(t, "uniportal", stateNew, "code-new")
	require.Equal(t, http.StatusOK, statusCode)
	require.Equal(t, true, body["success"], body)

	var created model.User
	require.NoError(t, model.DB.Where("username = ?", "newcolleague").First(&created).Error)
	assert.Equal(t, "newcolleague", created.DisplayName)
	assert.Equal(t, "newcolleague@huawei.com", created.Email)
	var subs []model.UserSubscription
	require.NoError(t, model.DB.Where("user_id = ?", created.Id).Find(&subs).Error)
	assert.Len(t, subs, 1)

	// 4. Cross-domain duplicate email prefix -> gets "-2" deduplicated username.
	stateDup, _ := startCustomOIDCFlow(t, "uniportal")
	currentUserInfo = map[string]any{
		"sub":          "uuid~new-sub-3",
		"email":        "newcolleague@h-partners.com",
		"name":         "张四",
		"account_type": "personal",
	}
	statusCode, body = executeOAuthCallback(t, "uniportal", stateDup, "code-dup")
	require.Equal(t, http.StatusOK, statusCode)
	require.Equal(t, true, body["success"], body)

	var createdDup model.User
	require.NoError(t, model.DB.Where("username = ?", "newcolleague-2").First(&createdDup).Error)
	assert.Equal(t, "newcolleague@h-partners.com", createdDup.Email)

	// 5. Reject non-personal account_type.
	stateNonPersonal, _ := startCustomOIDCFlow(t, "uniportal")
	currentUserInfo = map[string]any{
		"sub":          "uuid~public-sub-4",
		"email":        "bot@huawei.com",
		"account_type": "public",
	}
	_, body = executeOAuthCallback(t, "uniportal", stateNonPersonal, "code-public")
	assert.Equal(t, false, body["success"])
	assert.Contains(t, body["message"], "仅支持华为个人账号登录")

	// 6. Reject non-whitelisted email domain (including spoofing suffix like huawei.com.evil.com).
	for _, badEmail := range []string{"outsider@gmail.com", "spoof@huawei.com.evil.com", ""} {
		stateBad, _ := startCustomOIDCFlow(t, "uniportal")
		currentUserInfo = map[string]any{
			"sub":          "uuid~bad-email-" + badEmail,
			"email":        badEmail,
			"account_type": "personal",
		}
		_, body = executeOAuthCallback(t, "uniportal", stateBad, "code-bad")
		assert.Equal(t, false, body["success"], "expected rejection for email %q", badEmail)
	}
}
