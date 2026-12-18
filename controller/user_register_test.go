package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupRegisterTestEnv(t *testing.T, emailVerification bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB := model.DB
	prevRedis := common.RedisEnabled
	prevReg := common.RegisterEnabled
	prevPassReg := common.PasswordRegisterEnabled
	prevEmailVerify := common.EmailVerificationEnabled
	prevDomainRestrict := common.EmailDomainRestrictionEnabled
	prevWhitelist := append([]string(nil), common.EmailDomainWhitelist...)
	prevGenToken := constant.GenerateDefaultToken

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Log{}))

	model.DB = db
	common.RedisEnabled = false
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.EmailVerificationEnabled = emailVerification
	common.EmailDomainRestrictionEnabled = false
	common.EmailDomainWhitelist = nil
	constant.GenerateDefaultToken = false

	t.Cleanup(func() {
		model.DB = prevDB
		common.RedisEnabled = prevRedis
		common.RegisterEnabled = prevReg
		common.PasswordRegisterEnabled = prevPassReg
		common.EmailVerificationEnabled = prevEmailVerify
		common.EmailDomainRestrictionEnabled = prevDomainRestrict
		common.EmailDomainWhitelist = prevWhitelist
		constant.GenerateDefaultToken = prevGenToken
	})
}

func performRegisterRequest(t *testing.T, payload map[string]any) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(string(raw)))
	ctx.Request.Header.Set("Content-Type", "application/json")
	Register(ctx)

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return rec.Code, body
}

func TestRegisterDerivesUsernameFromEmailPrefixAndDeduplicates(t *testing.T) {
	setupRegisterTestEnv(t, true)
	common.EmailDomainRestrictionEnabled = true
	common.EmailDomainWhitelist = []string{"huawei.com", "hisilicon.com", "h-partners.com"}

	// 1. Normal registration without username (mixed-case email, ignored client username)
	common.RegisterVerificationCodeWithKey("zhangsan@huawei.com", "123456", common.EmailVerificationPurpose)
	code, body := performRegisterRequest(t, map[string]any{
		"username":          "should-be-ignored",
		"email":             "ZhangSan@huawei.com",
		"verification_code": "123456",
		"password":          "StrongPass123!",
	})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, true, body["success"])
	data, ok := body["data"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "zhangsan", data["username"])

	var first model.User
	require.NoError(t, model.DB.Where("username = ?", "zhangsan").First(&first).Error)
	require.Equal(t, "zhangsan", first.DisplayName)
	require.Equal(t, "zhangsan@huawei.com", first.Email)

	// Verify both derived username and full email can authenticate.
	loginByUsername := model.User{Username: "zhangsan", Password: "StrongPass123!"}
	require.NoError(t, loginByUsername.ValidateAndFill())
	loginByEmail := model.User{Username: "zhangsan@huawei.com", Password: "StrongPass123!"}
	require.NoError(t, loginByEmail.ValidateAndFill())

	// 2. Same local part on another allowed domain -> gets "-2" suffix
	common.RegisterVerificationCodeWithKey("zhangsan@hisilicon.com", "234567", common.EmailVerificationPurpose)
	code, body = performRegisterRequest(t, map[string]any{
		"email":             "zhangsan@hisilicon.com",
		"verification_code": "234567",
		"password":          "StrongPass123!",
	})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, true, body["success"])
	require.Equal(t, "zhangsan-2", body["data"].(map[string]any)["username"])

	// 3. Soft-deleted "zhangsan-3" occupies slot -> next registration skips to "zhangsan-4"
	deletedUser := model.User{Username: "zhangsan-3", Password: "unused-hash", Email: "deleted@huawei.com", AffCode: "del1"}
	require.NoError(t, model.DB.Create(&deletedUser).Error)
	require.NoError(t, model.DB.Delete(&deletedUser).Error)

	common.RegisterVerificationCodeWithKey("zhangsan@h-partners.com", "345678", common.EmailVerificationPurpose)
	code, body = performRegisterRequest(t, map[string]any{
		"email":             "zhangsan@h-partners.com",
		"verification_code": "345678",
		"password":          "StrongPass123!",
	})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, true, body["success"])
	require.Equal(t, "zhangsan-4", body["data"].(map[string]any)["username"])
}

func TestRegisterTruncatesLongEmailPrefixAndPreservesMaxLengthOnConflict(t *testing.T) {
	setupRegisterTestEnv(t, true)

	long1 := "abcdefghijklmnopqrstuvwx@example.com" // local part = 24 chars
	long2 := "abcdefghijklmnopqrstuvwx@other.com"

	common.RegisterVerificationCodeWithKey(long1, "111111", common.EmailVerificationPurpose)
	code, body := performRegisterRequest(t, map[string]any{
		"email":             long1,
		"verification_code": "111111",
		"password":          "StrongPass123!",
	})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, true, body["success"])
	u1 := body["data"].(map[string]any)["username"].(string)
	require.Equal(t, "abcdefghijklmnopqrst", u1)
	require.Len(t, u1, model.UserNameMaxLength)

	common.RegisterVerificationCodeWithKey(long2, "222222", common.EmailVerificationPurpose)
	code, body = performRegisterRequest(t, map[string]any{
		"email":             long2,
		"verification_code": "222222",
		"password":          "StrongPass123!",
	})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, true, body["success"])
	u2 := body["data"].(map[string]any)["username"].(string)
	require.Equal(t, "abcdefghijklmnopqr-2", u2)
	require.Len(t, u2, model.UserNameMaxLength)
}

func TestRegisterDoesNotConsumeVerificationCodeOnValidationError(t *testing.T) {
	setupRegisterTestEnv(t, true)

	common.RegisterVerificationCodeWithKey("lisi@example.com", "654321", common.EmailVerificationPurpose)
	// First attempt fails password min length validation (should not consume code)
	_, body := performRegisterRequest(t, map[string]any{
		"email":             "lisi@example.com",
		"verification_code": "654321",
		"password":          "short",
	})
	require.Equal(t, false, body["success"])

	// Second attempt with valid password and same verification code succeeds
	_, body = performRegisterRequest(t, map[string]any{
		"email":             "lisi@example.com",
		"verification_code": "654321",
		"password":          "ValidPass123!",
	})
	require.Equal(t, true, body["success"])
	require.Equal(t, "lisi", body["data"].(map[string]any)["username"])
}

func TestRegisterRequiresManualUsernameWhenEmailVerificationDisabled(t *testing.T) {
	setupRegisterTestEnv(t, false)

	_, body := performRegisterRequest(t, map[string]any{
		"email":    "wangwu@example.com",
		"password": "ValidPass123!",
	})
	require.Equal(t, false, body["success"])

	_, body = performRegisterRequest(t, map[string]any{
		"username": "wangwu",
		"password": "ValidPass123!",
	})
	require.Equal(t, true, body["success"])
	require.Equal(t, "wangwu", body["data"].(map[string]any)["username"])
}
