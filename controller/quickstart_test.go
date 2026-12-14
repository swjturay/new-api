package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/quickstart_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGetQuickstartConfigReturnsDefaultCatalog(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prev := quickstart_setting.GetQuickstartSetting().Catalog
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			quickstart_setting.CatalogOptionKey: prev,
		}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		quickstart_setting.CatalogOptionKey: "",
	}))

	router := gin.New()
	router.GET("/api/quickstart/config", GetQuickstartConfig)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/quickstart/config", nil)
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var body struct {
		Success bool                       `json:"success"`
		Data    quickstart_setting.Catalog `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.Len(t, body.Data.Agents, 6)
	require.Equal(t, "codex", body.Data.Agents[0].ID)
	require.NotEmpty(t, body.Data.Tips)
	require.NotEmpty(t, body.Data.Faqs)
}

func TestGetQuickstartConfigUsesOptionOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prev := quickstart_setting.GetQuickstartSetting().Catalog
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			quickstart_setting.CatalogOptionKey: prev,
		}))
	})

	override := `{"agents":[{"id":"codex","name":"Codex Custom","subtitle":"CLI","config_mode":"one_click","setup_agent_id":"codex","forms":[{"id":"cli","label":"CLI","needs_os":false,"cross_platform":{"command":"npm i -g @openai/codex"}}]}]}`
	require.NoError(t, quickstart_setting.ValidateCatalog(override))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		quickstart_setting.CatalogOptionKey: override,
	}))

	router := gin.New()
	router.GET("/api/quickstart/config", GetQuickstartConfig)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/quickstart/config", nil)
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var body struct {
		Success bool                       `json:"success"`
		Data    quickstart_setting.Catalog `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.Len(t, body.Data.Agents, 1)
	require.Equal(t, "Codex Custom", body.Data.Agents[0].Name)
	require.NotEmpty(t, body.Data.Tips)
	require.NotEmpty(t, body.Data.Faqs)
}
