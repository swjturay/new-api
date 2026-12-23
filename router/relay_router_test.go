package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestListModelsSupportsOpenAIAndGeminiAuthentication(t *testing.T) {
	setupRelayRouterTestDB(t)

	user := model.User{
		Username: "models-user",
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    100,
	}
	require.NoError(t, model.DB.Create(&user).Error)
	require.NoError(t, model.DB.Create(&model.Token{
		UserId:         user.Id,
		Key:            "modelstestkey",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		UnlimitedQuota: true,
	}).Error)

	engine := gin.New()
	SetRelayRouter(engine)

	tests := []struct {
		name           string
		path           string
		headerName     string
		expectedObject string
		expectedField  string
	}{
		{
			name:           "OpenAI bearer token",
			path:           "/v1/models",
			headerName:     "Authorization",
			expectedObject: "list",
			expectedField:  "data",
		},
		{
			name:          "Gemini API key header",
			path:          "/v1/models",
			headerName:    "x-goog-api-key",
			expectedField: "models",
		},
		{
			name:          "Gemini API key query",
			path:          "/v1/models?key=modelstestkey",
			expectedField: "models",
		},
		{name: "Codex versioned list", path: "/v1/models?client_version=0.150.0", headerName: "Authorization", expectedField: "models"},
		{name: "Codex root alias", path: "/models?client_version=0.150.0", headerName: "Authorization", expectedField: "models"},
		{name: "Codex backend alias", path: "/backend-api/codex/models", headerName: "Authorization", expectedField: "models"},
		{name: "Gemini versioned list", path: "/models?client_version=0.150.0", headerName: "x-goog-api-key", expectedField: "nextPageToken"},
		{name: "Anthropic versioned list", path: "/v1/models?client_version=0.150.0", headerName: "x-api-key", expectedField: "first_id"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			if test.headerName != "" {
				value := "modelstestkey"
				if test.headerName == "Authorization" {
					value = "Bearer " + value
				}
				request.Header.Set(test.headerName, value)
				if test.headerName == "x-api-key" {
					request.Header.Set("anthropic-version", "2023-06-01")
				}
			}

			engine.ServeHTTP(recorder, request)

			require.Equal(t, http.StatusOK, recorder.Code)
			var payload map[string]any
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
			assert.Contains(t, payload, test.expectedField)
			assert.NotContains(t, payload, "error")
			if strings.HasPrefix(test.name, "Codex") {
				assert.JSONEq(t, `{"models":[]}`, recorder.Body.String())
				etag := recorder.Header().Get("ETag")
				require.NotEmpty(t, etag)
				request.Header.Set("If-None-Match", etag)
				request.URL.Path, _, _ = strings.Cut(test.path, "?")
				cached := httptest.NewRecorder()
				engine.ServeHTTP(cached, request)
				assert.Equal(t, 304, cached.Code)
				assert.Empty(t, cached.Body.String())
			}
			if test.expectedObject != "" {
				assert.Equal(t, test.expectedObject, payload["object"])
			}
		})
	}
}

func TestGeminiRelayHandsLongRunningPredictionToPluginRoute(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	user := model.User{Username: "veo-user", Status: common.UserStatusEnabled, Group: "default", Quota: 100}
	require.NoError(t, model.DB.Create(&user).Error)
	require.NoError(t, model.DB.Create(&model.Token{UserId: user.Id, Key: "veotestkey", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}).Error)

	engine := gin.New()
	SetRelayRouter(engine)
	source, err := plugins.Source("google")
	require.NoError(t, err)
	registry := jsplugin.NewRegistry()
	_, err = registry.RegisterFactory(source, jsplugin.Options{Key: "google"})
	require.NoError(t, err)
	// The plugin route authenticates as in production, then names itself.
	handlers := func(generation *jsplugin.RoutingGeneration, group jsplugin.RouteGroup) []gin.HandlerFunc {
		production := productionPluginRouteHandlers(generation, group)
		return []gin.HandlerFunc{production[0], production[1], production[2], func(c *gin.Context) {
			c.String(http.StatusOK, "plugin %s for user %d", group.Bindings[0].Plugin.Meta.Key, c.GetInt("id"))
		}}
	}
	require.NoError(t, registry.SetGenerationPreparer(newPluginGenerationBuilder(engine.Routes(), nil, handlers).prepare))
	require.Empty(t, registry.RoutingErrors())
	previousRegistry := defaultPluginDispatcher.registry
	defaultPluginDispatcher.registry = registry
	t.Cleanup(func() { defaultPluginDispatcher.registry = previousRegistry })
	engine.NoRoute(defaultPluginDispatcher.dispatch)

	for _, testCase := range []struct {
		method   string
		path     string
		toPlugin bool
	}{
		{method: http.MethodPost, path: "/v1beta/models/veo-3.1-generate-preview:predictLongRunning", toPlugin: true},
		{method: http.MethodGet, path: "/v1beta/models/veo-3.1-generate-preview/operations/task_sample", toPlugin: true},
		{method: http.MethodPost, path: "/v1beta/models/gemini-2.5-flash:generateContent"},
	} {
		t.Run(testCase.path, func(t *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.path, strings.NewReader(`{}`))
			request.Header.Set("x-goog-api-key", "veotestkey")
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, request)

			if testCase.toPlugin {
				assert.Equal(t, fmt.Sprintf("plugin google for user %d", user.Id), recorder.Body.String())
				return
			}
			// The relay looks for a Gemini channel serving the model; there is none.
			assert.Equal(t, http.StatusNotFound, recorder.Code)
			assert.Contains(t, recorder.Body.String(), `"code":"model_not_found"`)
		})
	}
}

func setupRelayRouterTestDB(t *testing.T) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	originalIsMasterNode := common.IsMasterNode
	originalRedisEnabled := common.RedisEnabled
	originalSQLitePath := common.SQLitePath
	originalMainDatabaseType := common.MainDatabaseType()
	originalLogDatabaseType := common.LogDatabaseType()
	originalSQLDSN, hadSQLDSN := os.LookupEnv("SQL_DSN")

	common.IsMasterNode = false
	common.RedisEnabled = false
	common.SQLitePath = fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, os.Setenv("SQL_DSN", "local"))
	require.NoError(t, model.InitDB())
	model.LOG_DB = model.DB
	require.NoError(t, model.DB.AutoMigrate(&model.User{}, &model.Token{}, &model.Ability{}))

	t.Cleanup(func() {
		if sqlDB, err := model.DB.DB(); err == nil {
			_ = sqlDB.Close()
		}
		common.IsMasterNode = originalIsMasterNode
		common.RedisEnabled = originalRedisEnabled
		common.SQLitePath = originalSQLitePath
		common.SetDatabaseTypes(originalMainDatabaseType, originalLogDatabaseType)
		if hadSQLDSN {
			require.NoError(t, os.Setenv("SQL_DSN", originalSQLDSN))
		} else {
			require.NoError(t, os.Unsetenv("SQL_DSN"))
		}
	})
}

func TestRelayAliasPaths(t *testing.T) {
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	engine := gin.New()
	var original, canonical string
	engine.Use(func(c *gin.Context) {
		c.Next()
		original = common.GetContextKeyString(c, constant.ContextKeyOriginalRequestPath)
		canonical = c.Request.URL.Path
	})
	previousRegistry := jsplugin.DefaultRegistry
	jsplugin.DefaultRegistry = jsplugin.NewRegistry()
	t.Cleanup(func() { jsplugin.DefaultRegistry = previousRegistry })
	require.NotPanics(t, func() { SetRouter(engine, WebAssets{}) })
	for _, tc := range []struct {
		method, path string
		codex        bool
	}{
		{"GET", "/responses/test-id", true}, {"POST", "/responses", true}, {"GET", "/responses", true}, {"POST", "/responses/compact", true},
		{"POST", "/chat/completions", false}, {"POST", "/messages", false}, {"POST", "/messages/count_tokens", false},
		{"POST", "/alpha/search", true}, {"GET", "/models", true}, {"GET", "/models/test-model", false},
		{"POST", "/images/generations", false}, {"POST", "/images/edits", false},
	} {
		aliases := []string{tc.path}
		if tc.codex {
			aliases = append(aliases, "/backend-api/codex"+tc.path)
		}
		for _, alias := range aliases {
			t.Run(tc.method+" "+alias, func(t *testing.T) {
				response := httptest.NewRecorder()
				req := httptest.NewRequest(tc.method, alias+"?beta=true", nil)
				engine.ServeHTTP(response, req)
				require.Equal(t, http.StatusUnauthorized, response.Code)
				assert.Equal(t, alias, original)
				assert.Equal(t, "/v1"+tc.path, canonical)
				assert.Equal(t, "beta=true", req.URL.RawQuery)
				assert.Equal(t, relayconstant.Path2RelayMode(canonical), relayconstant.Path2RelayMode(alias))
			})
		}
	}
}

func TestRelayKeyFormats(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	user := model.User{Username: "key-format-user", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&user).Error)
	engine := gin.New()
	authenticated := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	engine.POST("/messages", middleware.TokenAuth(), authenticated)
	engine.GET("/models", middleware.TokenAuth(), authenticated)
	engine.GET("/read", middleware.TokenAuthReadOnly(), authenticated)
	for _, size := range []int{32, 64} {
		key := strings.Repeat("a", size)
		require.NoError(t, model.DB.Create(&model.Token{UserId: user.Id, Key: key, ExpiredTime: -1, UnlimitedQuota: true, Status: common.TokenStatusEnabled}).Error)
		for _, value := range []string{key, "sk-" + key} {
			for _, tc := range []struct{ method, path, header, credential string }{
				{"POST", "/messages", "Authorization", "Bearer " + value}, {"POST", "/messages", "x-api-key", value},
				{"GET", "/models", "x-goog-api-key", value}, {"GET", "/models?key=" + value, "", ""},
				{"GET", "/read", "Authorization", "Bearer " + value}, {"GET", "/read", "x-api-key", value},
			} {
				req := httptest.NewRequest(tc.method, tc.path, nil)
				if tc.header != "" {
					req.Header.Set(tc.header, tc.credential)
				}
				response := httptest.NewRecorder()
				engine.ServeHTTP(response, req)
				assert.Equal(t, http.StatusNoContent, response.Code)
			}
		}
	}
	// An invalid bearer credential must not silently switch read-only identities.
	req := httptest.NewRequest("GET", "/read", nil)
	req.Header.Set("Authorization", "Bearer invalid")
	req.Header.Set("x-api-key", strings.Repeat("a", 64))
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, req)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", user.Id).Update("status", common.TokenStatusDisabled).Error)
	for _, path := range []string{"/messages", "/read"} {
		method := http.MethodGet
		if path == "/messages" {
			method = http.MethodPost
		}
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("x-api-key", strings.Repeat("a", 64))
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		assert.Equal(t, http.StatusUnauthorized, response.Code)
	}
}

func TestCountClaudeTokensRoutes(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	require.NoError(t, model.DB.AutoMigrate(&model.Log{}))
	user := model.User{Id: 52431, Username: "count-tokens-user", Status: common.UserStatusEnabled, Group: "default", Quota: 100}
	require.NoError(t, model.DB.Create(&user).Error)
	key := strings.Repeat("c", 64)
	token := model.Token{UserId: user.Id, Key: key, ExpiredTime: -1, RemainQuota: 75, Status: common.TokenStatusEnabled, ModelLimitsEnabled: true, ModelLimits: "claude-test,other-group,claude-opus-5-5,claude-opus-4-6"}
	require.NoError(t, model.DB.Create(&token).Error)
	// Only an ability exists. A counting request must never need a channel.
	require.NoError(t, model.DB.Create(&[]model.Ability{
		{Group: "default", Model: "claude-test", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "claude-opus-*", ChannelId: 1, Enabled: true},
		{Group: "private", Model: "other-group", ChannelId: 2, Enabled: true},
	}).Error)
	engine := gin.New()
	SetRelayRouter(engine)
	const valid = `{"model":"claude-test","messages":[{"role":"user","content":"Hello"}]}`
	const rich = `{"model":"claude-test","max_tokens":20,"system":"You answer questions about cities.","tools":[{"name":"lookup","description":"Look up a city","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"Hello"}]}`
	request := func(path, body, credential string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-api-key", credential)
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, req)
		return res
	}
	checkError := func(res *httptest.ResponseRecorder, status int, kind string) {
		t.Helper()
		require.Equal(t, status, res.Code)
		var body map[string]any
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &body))
		require.Len(t, body, 2)
		assert.Equal(t, "error", body["type"])
		detail, ok := body["error"].(map[string]any)
		require.True(t, ok)
		require.Len(t, detail, 2)
		assert.Equal(t, kind, detail["type"])
		assert.NotEmpty(t, detail["message"])
	}
	for _, name := range []string{"claude-opus-5-5", "claude-opus-4-6"} {
		res := request("/v1/messages/count_tokens", strings.Replace(valid, "claude-test", name, 1), "sk-"+key)
		require.Equal(t, 200, res.Code, res.Body.String())
	}
	for _, path := range []string{"/v1/messages/count_tokens", "/messages/count_tokens"} {
		previous := 0
		for _, body := range []string{valid, rich} {
			res := request(path, body, "sk-"+key)
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			var result map[string]int
			require.NoError(t, common.Unmarshal(res.Body.Bytes(), &result))
			require.Len(t, result, 1)
			assert.Greater(t, result["input_tokens"], previous)
			previous = result["input_tokens"]
		}
		checkError(request(path, valid, ""), 401, "authentication_error")
		checkError(request(path, strings.ReplaceAll(valid, "claude-test", "forbidden"), key), 403, "permission_error")
		checkError(request(path, strings.ReplaceAll(valid, "claude-test", "other-group"), key), 404, "not_found_error")
		for _, body := range []string{"{", `{"model":"claude-test","messages":[{}]}`, `{"model":"claude-test","messages":[{"role":"user","content":[{"type":"text"}]}]}`, `{"messages":[{"role":"user","content":"Hello"}]}`} {
			checkError(request(path, body, key), 400, "invalid_request_error")
		}
	}

	effort := `{"model":"claude-test","messages":[{"role":"user","content":"hello"},{"role":"system","content":[],"output_config":{"effort":"high"}}]}`
	require.Equal(t, 200, request("/messages/count_tokens", effort, key).Code)

	previousEnabled, previousCount := setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitCount
	t.Cleanup(func() {
		setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitCount = previousEnabled, previousCount
	})
	setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitCount = true, 1
	// The shared in-memory limiter can already contain this user on a repeated test run.
	first := request("/messages/count_tokens", valid, key)
	require.Contains(t, []int{http.StatusOK, http.StatusTooManyRequests}, first.Code)
	checkError(request("/v1/messages/count_tokens", valid, key), 429, "rate_limit_error")
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	require.NoError(t, model.DB.First(&token, token.Id).Error)
	assert.Equal(t, 100, user.Quota)
	assert.Zero(t, user.UsedQuota)
	assert.Equal(t, 75, token.RemainQuota)
	assert.Zero(t, token.UsedQuota)
	var logs int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&logs).Error)
	assert.Zero(t, logs)
	setting.ModelRequestRateLimitEnabled = false
	require.NoError(t, model.DB.Migrator().DropTable(&model.Ability{}))
	checkError(request("/messages/count_tokens", valid, key), 500, "api_error")
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	checkError(request("/messages/count_tokens", valid, key), 500, "api_error")
}

type manifestTransport http.HandlerFunc

func (handler manifestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	handler(w, r)
	return w.Result(), nil
}

func TestCodexManifestRoutes(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	old := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = true
	t.Cleanup(func() { operation_setting.SelfUseModeEnabled = old })
	var calls atomic.Int32
	baseURL := "https://" + common.GetUUID() + ".invalid"
	client, err := service.GetHttpClientWithProxySettings("", (&model.Channel{}).GetSetting())
	require.NoError(t, err)
	oldTransport := client.Transport
	t.Cleanup(func() { client.Transport = oldTransport })
	client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Query().Get("client_version") == "native" {
			assert.Equal(t, constant.GetChannelBaseURL(constant.ChannelTypeCodex), r.URL.Scheme+"://"+r.URL.Host)
			assert.Equal(t, "Bearer oauth-token", r.Header.Get("Authorization"))
			assert.Equal(t, "account-id", r.Header.Get("ChatGPT-Account-Id"))
			assert.Equal(t, "/backend-api/codex/models", r.URL.Path)
		} else if strings.HasPrefix(r.URL.Query().Get("client_version"), "advanced") {
			assert.Empty(t, r.Header.Get("Authorization"))
			assert.Equal(t, "configured", r.Header.Get("X-Override"))
			assert.Equal(t, "/configured", r.URL.Path)
			switch r.URL.Query().Get("client_version") {
			case "advanced-header":
				assert.Equal(t, "channel-key", r.Header.Get("X-Custom-Key"))
			case "advanced-query":
				assert.Equal(t, "channel-key", r.URL.Query().Get("custom_key"))
			case "advanced-none":
				assert.Empty(t, r.Header.Get("X-Custom-Key"))
				assert.False(t, r.URL.Query().Has("custom_key"))
			}
		} else {
			assert.Equal(t, "Bearer channel-key", r.Header.Get("Authorization"))
		}
		if r.URL.Query().Get("client_version") == "test-unavailable" {
			w.WriteHeader(503)
			return
		}
		if r.URL.Query().Get("client_version") == "0.150.0" {
			if r.URL.Path == "/models" {
				fmt.Fprint(w, `{"models":[{"id":"openai-format"}]}`)
				return
			}
			assert.Equal(t, "/backend-api/codex/models", r.URL.Path)
		}

		fmt.Fprint(w, `{"models":[{"slug":"gpt-test","display_name":"Upstream model","priority":1,"supported_reasoning_levels":[{"effort":"high"},{"effort":"max"}],"default_reasoning_level":"max","future_field":9007199254740993},{"slug":"glm-5.4","display_name":"wrong channel"},{"slug":"private"},{"slug":"restricted"}]}`)
	})
	user := model.User{Username: "manifest-test", Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)
	key := strings.Repeat("a", 64)
	token := model.Token{UserId: user.Id, Key: key, Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true, ModelLimitsEnabled: true, ModelLimits: "gpt-test,deepseek-flash,glm-5.4,private,claude-opus-*"}
	require.NoError(t, model.DB.Create(&token).Error)
	channel := model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &baseURL, Setting: common.GetPointer(`{"max_reasoning_effort":"xhigh"}`), Key: "channel-key", Status: common.ChannelStatusEnabled}
	require.NoError(t, model.DB.Create(&channel).Error)
	for _, slug := range []string{"gpt-test", "deepseek-flash", "glm-5.4", "restricted", "private", "claude-opus-*"} {
		group := "default"
		if slug == "private" {
			group = "private"
		}
		channelID := channel.Id
		if slug == "glm-5.4" {
			channelID++
		}
		require.NoError(t, model.DB.Create(&model.Ability{Model: slug, ChannelId: channelID, Group: group, Enabled: true}).Error)
	}
	engine := gin.New()
	SetRelayRouter(engine)
	request := func(path, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer sk-"+key)
		req.Header.Set("If-None-Match", etag)
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, req)
		return res
	}
	list := request("/v1/models", "")
	require.Equal(t, 200, list.Code)
	assert.NotContains(t, list.Body.String(), "claude-opus-*")
	assert.Contains(t, list.Body.String(), "gpt-test")
	var etag string
	for _, path := range []string{"/v1/models?client_version=0.150.0", "/models?client_version=0.150.0", "/backend-api/codex/models"} {
		res := request(path, "")
		require.Equal(t, 200, res.Code)
		assert.Equal(t, "application/json; charset=utf-8", res.Header().Get("Content-Type"))
		require.NotEmpty(t, res.Header().Get("ETag"))
		if etag != "" {
			assert.Equal(t, etag, res.Header().Get("ETag"))
		}
		etag = res.Header().Get("ETag")
		var manifest struct{ Models []map[string]any }
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &manifest))
		require.Len(t, manifest.Models, 3)
		for i, slug := range []string{"deepseek-flash", "glm-5.4"} {
			assert.Equal(t, slug, manifest.Models[i]["slug"])
			assert.Equal(t, []any{"text"}, manifest.Models[i]["input_modalities"])
			assert.Equal(t, true, manifest.Models[i]["supported_in_api"])
		}
		assert.Equal(t, "Upstream model", manifest.Models[2]["display_name"])
		assert.Equal(t, "high", manifest.Models[2]["default_reasoning_level"])
		assert.Len(t, manifest.Models[2]["supported_reasoning_levels"], 1)
		assert.Contains(t, res.Body.String(), "9007199254740993")
		for _, match := range []string{etag, strings.Trim(etag, "\""), "W/" + etag, "\"different\", W/" + etag, "*"} {
			res = request(path, match)
			assert.Equal(t, 304, res.Code)
			assert.Empty(t, res.Body.String())
			assert.Equal(t, etag, res.Header().Get("ETag"))
		}
	}
	assert.EqualValues(t, 2, calls.Load())
	t.Run("group cap on a cached manifest", func(t *testing.T) {
		caps := ratio_setting.GetGroupRatioSetting().GroupMaxReasoningEffort
		saved := caps.ReadAll()
		t.Cleanup(func() {
			caps.Clear()
			caps.AddAll(saved)
		})
		caps.Set("default", "low")
		res := request("/models?client_version=0.150.0", etag)
		require.Equal(t, http.StatusOK, res.Code)
		var manifest struct{ Models []map[string]any }
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &manifest))
		require.Len(t, manifest.Models, 3)
		entry := manifest.Models[2]
		assert.Equal(t, "gpt-test", entry["slug"])
		assert.Empty(t, entry["supported_reasoning_levels"])
		assert.NotContains(t, entry, "default_reasoning_level")
		assert.EqualValues(t, 2, calls.Load())
	})
	assert.Equal(t, http.StatusNotModified, request("/models?client_version=0.150.0", etag).Code)
	failed := request("/models?client_version=test-unavailable", etag)
	assert.Equal(t, 200, failed.Code)
	assert.NotContains(t, failed.Body.String(), "Upstream model")
	assert.Contains(t, failed.Body.String(), `"display_name":"gpt-test"`)
	require.NoError(t, model.DB.Model(&channel).Updates(map[string]any{"type": constant.ChannelTypeAdvancedCustom, "header_override": `{"X-Override":"configured"}`}).Error)
	before := calls.Load()
	assert.NotContains(t, request("/models?client_version=advanced-unconfigured", "").Body.String(), "Upstream model")
	assert.Equal(t, before, calls.Load())
	for _, tc := range []struct{ version, auth string }{
		{"advanced-header", `{"type":"header","name":"X-Custom-Key","value":"{api_key}"}`},
		{"advanced-query", `{"type":"query","name":"custom_key","value":"{api_key}"}`},
		{"advanced-none", `{"type":"none"}`},
	} {
		settings := fmt.Sprintf(`{"advanced_custom":{"advanced_routes":[{"incoming_path":"/v1/models","upstream_path":"/configured","auth":%s}]}}`, tc.auth)
		require.NoError(t, model.DB.Model(&channel).Update("settings", settings).Error)
		before = calls.Load()
		for range 2 {
			assert.Contains(t, request("/models?client_version="+tc.version, "").Body.String(), "Upstream model")
		}
		assert.EqualValues(t, 1, calls.Load()-before)
	}
	require.NoError(t, model.DB.Model(&channel).Updates(map[string]any{"type": constant.ChannelTypeCodex, "base_url": nil, "key": `{"access_token":"oauth-token","account_id":"account-id"}`}).Error)
	assert.Contains(t, request("/models?client_version=native", "").Body.String(), "Upstream model")
	operation_setting.SelfUseModeEnabled = false
	filtered := request("/models?client_version=native", "")
	assert.NotContains(t, filtered.Body.String(), "gpt-test")

}

func TestCodexManifestSkipsLowerPriorityFallbackWhenCovered(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	old := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = true
	t.Cleanup(func() { operation_setting.SelfUseModeEnabled = old })

	primaryHost := common.GetUUID() + ".primary.invalid"
	fallbackHost := common.GetUUID() + ".fallback.invalid"
	extraHost := common.GetUUID() + ".extra.invalid"
	primaryURL := "https://" + primaryHost
	fallbackURL := "https://" + fallbackHost
	extraURL := "https://" + extraHost

	var primaryCalls, fallbackCalls, extraCalls atomic.Int32
	client, err := service.GetHttpClientWithProxySettings("", (&model.Channel{}).GetSetting())
	require.NoError(t, err)
	oldTransport := client.Transport
	t.Cleanup(func() { client.Transport = oldTransport })
	client.Transport = manifestTransport(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Host {
		case primaryHost:
			primaryCalls.Add(1)
			fmt.Fprint(w, `{"models":[{"slug":"gpt-6.3-astra","display_name":"Primary Astra","priority":1}]}`)
		case fallbackHost:
			fallbackCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		case extraHost:
			extraCalls.Add(1)
			fmt.Fprint(w, `{"models":[{"slug":"gpt-extra","display_name":"Extra Model","priority":2}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	user := model.User{Username: "manifest-prio-test", Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)
	key := strings.Repeat("b", 64)
	token := model.Token{UserId: user.Id, Key: key, Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
	require.NoError(t, model.DB.Create(&token).Error)

	// Create lower-priority fallback with a LOWER channel ID to ensure priority ordering beats ID ordering.
	fallbackPrio := int64(1)
	primaryPrio := int64(20)
	extraPrio := int64(5)
	fallbackCh := model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &fallbackURL, Priority: &fallbackPrio, Key: "fb-key", Status: common.ChannelStatusEnabled}
	primaryCh := model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &primaryURL, Priority: &primaryPrio, Key: "pri-key", Status: common.ChannelStatusEnabled}
	extraCh := model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &extraURL, Priority: &extraPrio, Key: "ex-key", Status: common.ChannelStatusEnabled}
	require.NoError(t, model.DB.Create(&fallbackCh).Error)
	require.NoError(t, model.DB.Create(&primaryCh).Error)
	require.NoError(t, model.DB.Create(&extraCh).Error)

	// Primary & fallback both advertise gpt-6.3-astra + gpt-image-2 (which has no Codex manifest entry).
	for _, slug := range []string{"gpt-6.3-astra", "gpt-image-2"} {
		require.NoError(t, model.DB.Create(&model.Ability{Model: slug, ChannelId: primaryCh.Id, Group: "default", Enabled: true}).Error)
		require.NoError(t, model.DB.Create(&model.Ability{Model: slug, ChannelId: fallbackCh.Id, Group: "default", Enabled: true}).Error)
	}
	// Extra channel serves a distinct model not covered by primary.
	require.NoError(t, model.DB.Create(&model.Ability{Model: "gpt-extra", ChannelId: extraCh.Id, Group: "default", Enabled: true}).Error)

	engine := gin.New()
	SetRelayRouter(engine)
	req := httptest.NewRequest("GET", "/v1/models?client_version=0.180.0", nil)
	req.Header.Set("Authorization", "Bearer sk-"+key)
	res := httptest.NewRecorder()
	engine.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code)

	assert.EqualValues(t, 1, primaryCalls.Load(), "primary channel should be probed first")
	assert.EqualValues(t, 0, fallbackCalls.Load(), "lower-priority fallback covering the same models should be skipped")
	assert.EqualValues(t, 1, extraCalls.Load(), "channel serving uncovered models should still be probed")
	assert.Contains(t, res.Body.String(), `"display_name":"Primary Astra"`)
	assert.Contains(t, res.Body.String(), `"display_name":"Extra Model"`)
	assert.Contains(t, res.Body.String(), `"slug":"gpt-image-2"`)
}

func TestClampCodexManifestReasoningLevels(t *testing.T) {
	var entry map[string]any
	require.NoError(t, common.UnmarshalJsonStr(`{"default_reasoning_level":"high","supported_reasoning_levels":[{"effort":"low","description":"Quick"},{"effort":"high"}]}`, &entry))
	service.ClampCodexManifestReasoningLevels(entry, "medium")
	assert.Equal(t, "low", entry["default_reasoning_level"])
	assert.Equal(t, []any{map[string]any{"effort": "low", "description": "Quick"}}, entry["supported_reasoning_levels"])
	service.ClampCodexManifestReasoningLevels(entry, "none")
	assert.Empty(t, entry["supported_reasoning_levels"])
	assert.NotContains(t, entry, "default_reasoning_level")
}

func TestCompatibleUsageRoutes(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) { testCompatibleUsageRoutes(t, dialect) })
	}
}

func testCompatibleUsageRoutes(t *testing.T, dialect string) {
	oldLimit := common.CriticalRateLimitEnable
	common.CriticalRateLimitEnable = false
	t.Cleanup(func() { common.CriticalRateLimitEnable = oldLimit })

	var driver gorm.Dialector
	if dialect != "sqlite" {
		env := "TEST_" + strings.ToUpper(dialect) + "_DSN"
		dsn := os.Getenv(env)
		if dsn == "" {
			t.Skip(env + " is not configured")
		}
		if dialect == "mysql" {
			driver = mysql.Open(dsn)
		} else {
			driver = postgres.Open(dsn)
		}
	}
	setupRelayRouterTestDB(t)
	common.SetLogDatabaseType(common.DatabaseType(dialect))
	require.NoError(t, i18n.Init())
	versionQuery := "SELECT sqlite_version()"
	if driver == nil {
		require.NoError(t, model.DB.AutoMigrate(&model.Log{}))
	} else {
		// Use a connection-local log table, including on a populated test database.
		db, err := gorm.Open(driver)
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(1)
		previous := model.LOG_DB
		model.LOG_DB = db
		t.Cleanup(func() { model.LOG_DB = previous; assert.NoError(t, sqlDB.Close()) })
		require.NoError(t, db.Exec("CREATE TEMPORARY TABLE logs (id INTEGER, user_id INTEGER, token_id INTEGER, type INTEGER, created_at BIGINT, model_name VARCHAR(255), prompt_tokens INTEGER, completion_tokens INTEGER, quota INTEGER, other TEXT)").Error)
		versionQuery = "SELECT version()"
	}
	var version string
	require.NoError(t, model.LOG_DB.Raw(versionQuery).Scan(&version).Error)
	t.Logf("%s %s", dialect, version)
	user := model.User{Username: "usage-test", Status: common.UserStatusEnabled, Group: "default", Quota: 2000000}
	require.NoError(t, model.DB.Create(&user).Error)
	key := strings.Repeat("c", 64)
	token := model.Token{UserId: user.Id, Key: key, Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 500000, UsedQuota: 250000}
	require.NoError(t, model.DB.Create(&token).Error)
	zone, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	now := time.Now().In(zone)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	for _, log := range []model.Log{
		{UserId: user.Id, TokenId: token.Id, Type: model.LogTypeConsume, CreatedAt: midnight.Unix(), ModelName: "current", PromptTokens: 3, CompletionTokens: 4, Quota: 250000},
		{UserId: user.Id, TokenId: token.Id, Type: model.LogTypeConsume, CreatedAt: midnight.Unix() - 1, ModelName: "previous", PromptTokens: 9},
		{UserId: user.Id, TokenId: token.Id, Type: model.LogTypeConsume, CreatedAt: midnight.AddDate(0, 0, -91).Unix(), ModelName: "old"},
		{UserId: user.Id, TokenId: token.Id + 1, Type: model.LogTypeConsume, CreatedAt: now.Unix(), ModelName: "other-token"},
		{UserId: user.Id + 1, TokenId: token.Id, Type: model.LogTypeConsume, CreatedAt: now.Unix(), ModelName: "other-user"},
		{UserId: user.Id, TokenId: token.Id, Type: model.LogTypeRefund, CreatedAt: now.Unix(), ModelName: "current", Quota: 50000},
		{UserId: user.Id, TokenId: token.Id, Type: model.LogTypeConsume, CreatedAt: now.Unix(), ModelName: "current", Quota: 25000, Other: `{"pre_consumed_quota":250000}`},
	} {
		require.NoError(t, model.LOG_DB.Table("logs").Create(map[string]any{
			"user_id": log.UserId, "token_id": log.TokenId, "type": log.Type, "created_at": log.CreatedAt,
			"model_name": log.ModelName, "prompt_tokens": log.PromptTokens, "completion_tokens": log.CompletionTokens, "quota": log.Quota, "other": log.Other,
		}).Error)
	}
	engine := gin.New()
	SetRelayRouter(engine, webFallback(WebAssets{IndexPage: []byte("SPA")}, func(c *gin.Context) { c.Next() })...)
	request := func(path, header, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if header != "" {
			value := "sk-" + key
			if header == "Authorization" {
				value = "Bearer " + value
			}
			req.Header.Set(header, value)
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("Accept-Language", "en")
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, req)
		return res
	}
	for _, path := range []string{"/v1/usage", "/usage"} {
		for _, header := range []string{"Authorization", "x-api-key"} {
			res := request(path+"?timezone=Asia%2FShanghai&start_date="+midnight.Format(time.DateOnly), header, "text/html")
			require.Equal(t, 200, res.Code, res.Body.String())
			var data map[string]any
			require.NoError(t, common.Unmarshal(res.Body.Bytes(), &data))
			assert.Equal(t, "quota_limited", data["mode"])
			assert.Equal(t, true, data["isValid"])
			assert.Equal(t, "active", data["status"])
			assert.Equal(t, 1.0, data["remaining"])
			assert.Equal(t, map[string]any{"unit": "USD", "used": 0.5, "limit": 1.5, "remaining": 1.0}, data["quota"])
			today := map[string]any{"requests": 1.0, "input_tokens": 3.0, "output_tokens": 4.0, "total_tokens": 7.0, "cost": 0.55, "actual_cost": 0.45}
			usage := data["usage"].(map[string]any)
			assert.Equal(t, today, usage["today"])
			assert.Equal(t, map[string]any{"requests": 3.0, "input_tokens": 12.0, "output_tokens": 4.0, "total_tokens": 16.0, "cost": 0.55, "actual_cost": 0.45}, usage["total"])
			daily := data["daily_usage"].([]any)
			require.Len(t, daily, 2)
			assert.Equal(t, midnight.AddDate(0, 0, -1).Format(time.DateOnly), daily[0].(map[string]any)["date"])
			today["date"] = midnight.Format(time.DateOnly)
			assert.Equal(t, today, daily[1])
			delete(today, "date")
			today["model"] = "current"
			assert.Equal(t, []any{today}, data["model_stats"])
		}
	}
	for _, q := range []string{"days=0", "days=91", "days=", "days=no", "start_date=2025-02-30", "end_date=bad"} {
		res := request("/usage?"+q, "x-api-key", "application/json")
		assert.Equal(t, 400, res.Code)
		if strings.HasPrefix(q, "days=") {
			assert.JSONEq(t, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid days, allowed range is 1-90"}}`, res.Body.String())
		}
	}
	for _, path := range []string{"/models", "/models/metadata"} {
		assert.Equal(t, "SPA", request(path, "", "application/json;q=0.2, text/html").Body.String())
		for _, suffix := range []string{"?key=invalid", "?client_version="} {
			assert.Equal(t, 401, request(path+suffix, "", "text/html").Code)
		}
		assert.Equal(t, 401, request(path, "", "application/json").Code)
	}
	browser := request("/usage", "", "text/html")
	assert.Equal(t, "SPA", browser.Body.String())
	for _, accept := range []string{"application/json", "*/*", "application/json, text/html;q=0.1", "text/html;q=0"} {
		assert.Equal(t, 401, request("/usage", "", accept).Code)
	}
	for _, tc := range []struct {
		status            int
		remain            int
		expired           int64
		unlimited, wallet bool
		want              string
	}{
		{common.TokenStatusExhausted, 0, -1, false, false, "quota_exhausted"},
		{common.TokenStatusEnabled, 100, 0, false, false, "expired"},
		{common.TokenStatusEnabled, -9, -1, false, false, "quota_exhausted"},
		{common.TokenStatusExpired, 100, now.Unix() - 1, false, false, "expired"},
		{common.TokenStatusEnabled, 100, now.Unix() - 1, false, false, "expired"},
		{common.TokenStatusEnabled, 0, -1, true, false, "active"},
		{common.TokenStatusEnabled, 0, -1, true, true, "active"},
		{common.TokenStatusDisabled, 0, -1, true, true, "disabled"},
	} {
		require.NoError(t, model.DB.Model(&token).Updates(map[string]any{"status": tc.status, "expired_time": tc.expired, "remain_quota": tc.remain, "unlimited_quota": tc.unlimited, "allow_user_quota_query": tc.wallet}).Error)
		res := request("/usage?days=1", "Authorization", "text/html")
		if tc.status == common.TokenStatusDisabled {
			assert.Equal(t, 401, res.Code)
			continue
		}
		require.Equal(t, 200, res.Code)
		var data map[string]any
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &data))
		assert.Equal(t, tc.want, data["status"])
		assert.Equal(t, true, data["isValid"])
		if tc.expired != -1 {
			assert.Equal(t, 0.0, data["days_until_expiry"])
			assert.Equal(t, time.Unix(tc.expired, 0).UTC().Format(time.RFC3339), data["expires_at"])
		}
		if tc.unlimited {
			assert.Equal(t, "unrestricted", data["mode"])
			assert.Equal(t, "unlimited", data["planName"])
			if tc.wallet {
				assert.Equal(t, 4.0, data["balance"])
				assert.Equal(t, 4.0, data["remaining"])
			} else {
				assert.NotContains(t, data, "remaining")
				assert.NotContains(t, data, "balance")
			}
		} else {
			assert.Equal(t, float64(max(0, tc.remain))/common.QuotaPerUnit, data["remaining"])
		}
	}
	require.NoError(t, model.DB.Model(&token).Update("status", common.TokenStatusEnabled).Error)
	if dialect == "sqlite" {
		require.NoError(t, model.LOG_DB.Exec("DROP TABLE logs").Error)
		assert.Contains(t, request("/usage", "Authorization", "application/json").Body.String(), `"stats_available":false`)
	}
	deniedIP := "203.0.113.19"
	require.NoError(t, model.DB.Model(&token).Updates(map[string]any{"status": common.TokenStatusEnabled, "allow_ips": deniedIP}).Error)
	assert.Equal(t, 403, request("/usage", "x-api-key", "text/html").Code)
	require.NoError(t, model.DB.Model(&token).Update("allow_ips", nil).Error)
	require.NoError(t, model.DB.Model(&user).Update("status", common.UserStatusDisabled).Error)
	assert.Equal(t, 403, request("/v1/usage", "Authorization", "").Code)
}

func TestCompatibleUsageCriticalRateLimit(t *testing.T) {
	oldRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedis })
	enabled, limit := common.CriticalRateLimitEnable, common.CriticalRateLimitNum
	common.CriticalRateLimitEnable, common.CriticalRateLimitNum = true, 0
	t.Cleanup(func() { common.CriticalRateLimitEnable, common.CriticalRateLimitNum = enabled, limit })
	engine := gin.New()
	SetRelayRouter(engine, func(c *gin.Context) { c.String(200, "dashboard") })
	for _, path := range []string{"/v1/usage", "/usage"} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest("GET", path, nil))
		assert.Equal(t, 429, recorder.Code)
	}
	req := httptest.NewRequest("GET", "/usage", nil)
	req.Header.Set("Accept", "text/html")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	assert.Equal(t, "dashboard", recorder.Body.String())
}

func TestRelayUserConcurrencyRoutes(t *testing.T) {
	require.NoError(t, i18n.Init())
	setupRelayRouterTestDB(t)
	user := model.User{Username: "limit-user", Quota: 100, Group: "default", MaxConcurrency: 1}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "limitedrequests", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true, AllowUserQuotaQuery: true}
	require.NoError(t, model.DB.Create(&token).Error)
	require.NoError(t, model.DB.AutoMigrate(&model.Log{}))
	engine := gin.New()
	SetRelayRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	release, err := service.AcquireUserSlot(t.Context(), user.Id, 1, "in-flight")
	require.NoError(t, err)
	defer release()
	for _, path := range []string{"/chat/completions", "/v1/responses", "/images/generations", "/v1beta/models/example:generateContent", "/models", "/usage", "/messages/count_tokens"} {
		method := http.MethodPost
		if path == "/models" || path == "/usage" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{"model":"example","messages":[{"role":"user","content":"hello"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token.Key)
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, req)
		switch path {
		case "/models", "/usage", "/messages/count_tokens":
			assert.NotEqual(t, 429, recorder.Code, path)
		default:
			assert.Equal(t, 429, recorder.Code, path)
			assert.Contains(t, recorder.Body.String(), "user_concurrency_limit_exceeded", path)
		}
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Count(&count).Error)
	assert.Zero(t, count)
}
