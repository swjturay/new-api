package controller

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateOptionRejectsInvalidGeminiSafetyThreshold(t *testing.T) {
	response := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(response)
	context.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/option/",
		strings.NewReader(`{"key":"gemini.safety_settings","value":"{\"default\":\"BLOCK_SOME\"}"}`),
	)

	UpdateOption(context)

	assert.Equal(t, http.StatusOK, response.Code)
	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	assert.False(t, payload.Success)
	assert.Contains(t, payload.Message, "BLOCK_SOME")
}

func TestDepartmentAndConcurrencyOptions(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	previous := setting.DefaultUserMaxConcurrency.Load()
	common.OptionMapRWMutex.Lock()
	originalMap := common.OptionMap
	common.OptionMap = maps.Clone(originalMap)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		setting.DefaultUserMaxConcurrency.Store(previous)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = originalMap
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}))
	model.InitOptionMap()
	assert.Equal(t, setting.DefaultDepartmentOptions, common.OptionMap["DepartmentOptions"])
	for _, tc := range []struct {
		key, value string
		ok         bool
	}{
		{"DepartmentOptions", `[" 研发 ","销售","研发"]`, true}, {"DepartmentOptions", `[" "]`, false}, {"DepartmentOptions", `null`, false}, {"DepartmentOptions", `"{}"`, false},
		{"DefaultUserMaxConcurrency", "3", true}, {"DefaultUserMaxConcurrency", "-1", false}, {"DefaultUserMaxConcurrency", "1.5", false},
	} {
		resp := adminUserRequest("PUT", "/api/option/", fmt.Sprintf(`{"key":%q,"value":%s}`, tc.key, tc.value), "", identity, common.RoleAdminUser, nil, UpdateOption)
		assert.Contains(t, resp.Body.String(), fmt.Sprintf(`"success":%t`, tc.ok))
	}
	assert.EqualValues(t, 3, setting.DefaultUserMaxConcurrency.Load())
	var option model.Option
	require.NoError(t, model.DB.Where(&model.Option{Key: "DepartmentOptions"}).First(&option).Error)
	assert.JSONEq(t, `["研发","销售"]`, option.Value)
}
