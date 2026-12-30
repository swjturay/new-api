package controller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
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
	previousQueueTimeout := setting.UserConcurrencyQueueTimeoutSeconds.Load()
	previousMaxQueue := setting.UserConcurrencyMaxQueueSize.Load()
	common.OptionMapRWMutex.Lock()
	originalMap := common.OptionMap
	common.OptionMap = maps.Clone(originalMap)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		setting.DefaultUserMaxConcurrency.Store(previous)
		setting.UserConcurrencyQueueTimeoutSeconds.Store(previousQueueTimeout)
		setting.UserConcurrencyMaxQueueSize.Store(previousMaxQueue)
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
		{"UserConcurrencyQueueTimeoutSeconds", "60", true}, {"UserConcurrencyQueueTimeoutSeconds", "-1", false}, {"UserConcurrencyQueueTimeoutSeconds", "301", false},
		{"UserConcurrencyMaxQueueSize", "12", true}, {"UserConcurrencyMaxQueueSize", "-1", false}, {"UserConcurrencyMaxQueueSize", "101", false},
	} {
		resp := adminUserRequest("PUT", "/api/option/", fmt.Sprintf(`{"key":%q,"value":%s}`, tc.key, tc.value), "", identity, common.RoleAdminUser, nil, UpdateOption)
		assert.Contains(t, resp.Body.String(), fmt.Sprintf(`"success":%t`, tc.ok))
	}
	assert.EqualValues(t, 3, setting.DefaultUserMaxConcurrency.Load())
	assert.EqualValues(t, 60, setting.UserConcurrencyQueueTimeoutSeconds.Load())
	assert.EqualValues(t, 12, setting.UserConcurrencyMaxQueueSize.Load())
	var option model.Option
	require.NoError(t, model.DB.Where(&model.Option{Key: "DepartmentOptions"}).First(&option).Error)
	assert.JSONEq(t, `["研发","销售"]`, option.Value)
}

func TestRegistrationSubscriptionPlans(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SystemTask{}))
	previousIDs := setting.GetDefaultRegisterSubscriptionPlanIDs()
	payment := operation_setting.GetPaymentSetting()
	oldPayment := *payment
	oldRegister, oldPassword, oldEmail, oldToken := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken
	common.OptionMapRWMutex.Lock()
	oldMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	maps.Copy(common.OptionMap, oldMap)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		*payment = oldPayment
		common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken = oldRegister, oldPassword, oldEmail, oldToken
		setting.SetDefaultRegisterSubscriptionPlanIDs(previousIDs)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = oldMap
		common.OptionMapRWMutex.Unlock()
	})
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken = true, true, false, false
	payment.ComplianceConfirmed, payment.ComplianceTermsVersion = false, operation_setting.CurrentComplianceTermsVersion
	plans := []model.SubscriptionPlan{
		{Title: "General", Enabled: true, QuotaResetPeriod: "daily", TotalAmount: 120},
		{Title: "Vendor", VendorIDs: model.VendorIDs{7}, Enabled: true, QuotaResetPeriod: "daily", TotalAmount: 150, UpgradeGroup: "vendor", AllowWalletOverflow: common.GetPointer(false)},
	}
	require.NoError(t, model.DB.Create(&plans).Error)
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	// Bound the regression even if registration tries to borrow a second connection.
	dbCtx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	model.DB = model.DB.WithContext(dbCtx)
	sqlDB.SetMaxOpenConns(1)
	first, second := plans[0].Id, plans[1].Id
	key := setting.RegisterSubscriptionPlansOption
	raw := fmt.Sprintf("[%d,%d,%d]", second, first, first)
	require.ErrorContains(t, model.UpdateOption(key, raw), "compliance terms")
	payment.ComplianceConfirmed = true
	resp := adminUserRequest("PUT", "/api/option/", fmt.Sprintf(`{"key":%q,"value":%q}`, key, raw), "", identity, common.RoleRootUser, nil, UpdateOption)
	require.Contains(t, resp.Body.String(), `"success":true`)
	for _, invalid := range []string{"[999999]", "[1.00000000000000001]", `["1"]`} {
		resp := adminUserRequest("PUT", "/api/option/", fmt.Sprintf(`{"key":%q,"value":%s}`, key, invalid), "", identity, common.RoleRootUser, nil, UpdateOption)
		require.Contains(t, resp.Body.String(), `"success":false`)
	}
	require.NoError(t, model.DB.Model(&plans[0]).Update("upgrade_group", "staff").Error)
	require.ErrorContains(t, model.UpdateOption(key, raw), "Only one default subscription plan")
	require.ErrorContains(t, model.UpdateOptionsBulk(map[string]string{key: raw, "ServerAddress": "https://example.com"}), "Only one default subscription plan")
	require.NoError(t, model.DB.Model(&plans[0]).Update("upgrade_group", "").Error)
	want := fmt.Sprintf("[%d,%d]", first, second)
	var option model.Option
	require.NoError(t, model.DB.First(&option, &model.Option{Key: key}).Error)
	assert.Equal(t, want, option.Value)
	setting.SetDefaultRegisterSubscriptionPlanIDs(nil)
	require.NoError(t, model.LoadOptionsFromDatabase())
	assert.Equal(t, []int{first, second}, setting.GetDefaultRegisterSubscriptionPlanIDs())

	create := func(name string, admin bool) []model.UserSubscription {
		t.Helper()
		body := fmt.Sprintf(`{"username":%q,"password":"test-password-12345","role":%d}`, name, common.RoleCommonUser)
		resp := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(resp)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(body))
		if admin {
			// The admin creation endpoint receives its role from middleware.
			ctx.Set("role", common.RoleAdminUser)
			CreateUser(ctx)
		} else {
			Register(ctx)
		}
		require.Contains(t, resp.Body.String(), `"success":true`)
		var user model.User
		require.NoError(t, model.DB.Where("username = ?", name).First(&user).Error)
		var subs []model.UserSubscription
		require.NoError(t, model.DB.Where("user_id = ?", user.Id).Order("plan_id").Find(&subs).Error)
		return subs
	}
	subs := create("signup-both", false)
	require.Len(t, subs, 2)
	for i, sub := range subs {
		assert.Equal(t, plans[i].Id, sub.PlanId)
		assert.Equal(t, plans[i].TotalAmount, sub.AmountTotal)
		assert.Equal(t, "active", sub.Status)
		assert.Equal(t, "register", sub.Source)
		assert.Greater(t, sub.NextResetTime, sub.StartTime)
		assert.Greater(t, sub.EndTime, sub.NextResetTime)
	}
	assert.False(t, subs[1].AllowWalletOverflow)
	assert.Equal(t, "vendor", subs[1].UpgradeGroup)
	assert.Empty(t, create("admin-created", true))
	// Fail the second grant after the first has been written.
	const callback = "test:registration_grant_failure"
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if sub, ok := tx.Statement.Dest.(*model.UserSubscription); ok && sub.PlanId == second {
			tx.AddError(errors.New("simulated subscription write failure"))
		}
	}))
	resp = httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(`{"username":"grant-failed","password":"test-password-12345"}`))
	Register(ctx)
	require.NoError(t, model.DB.Callback().Create().Remove(callback))
	require.Contains(t, resp.Body.String(), `"success":false`)
	var count int64
	require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", "grant-failed").Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, model.DB.Model(&model.UserSubscription{}).Count(&count).Error)
	assert.EqualValues(t, 2, count)
	require.NoError(t, model.DB.Model(&plans[0]).Update("enabled", false).Error)
	require.ErrorContains(t, model.UpdateOption(key, raw), "missing or disabled")
	subs = create("signup-one", false)
	require.Len(t, subs, 1)
	assert.Equal(t, second, subs[0].PlanId)
	require.NoError(t, model.DB.Delete(&plans[1]).Error)
	assert.Empty(t, create("signup-stale", false))
	require.NoError(t, model.UpdateOption(key, "[]"))
	assert.Empty(t, setting.GetDefaultRegisterSubscriptionPlanIDs())
}
