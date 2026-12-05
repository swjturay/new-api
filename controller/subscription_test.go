package controller

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVendorScopedPlanAPI(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.SubscriptionPlan{}, &model.Vendor{}, &model.SystemTask{}))
	payment := operation_setting.GetPaymentSetting()
	before := *payment
	t.Cleanup(func() { *payment = before; assert.NoError(t, model.PurgeSubscriptionPlanCache()) })
	payment.ComplianceConfirmed = true
	payment.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
	require.NoError(t, db.Create(&[]model.Vendor{{Id: 5, Name: "one"}, {Id: 2, Name: "two"}}).Error)
	response := adminUserRequest("POST", "/", `{"plan":{"title":"scoped","vendor_ids":[5,2,5]}}`, "", identity, common.RoleAdminUser, nil, AdminCreateSubscriptionPlan)
	require.Contains(t, response.Body.String(), `"success":true`)
	var data struct {
		Data model.SubscriptionPlan `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &data))
	assert.Equal(t, model.VendorIDs{2, 5}, data.Data.VendorIDs)
	params := gin.Params{{Key: "id", Value: fmt.Sprint(data.Data.Id)}}
	for _, invalid := range []string{"[-1]", "[0]", "[2,99]"} {
		for _, fn := range []gin.HandlerFunc{AdminCreateSubscriptionPlan, AdminUpdateSubscriptionPlan} {
			response = adminUserRequest("PUT", "/", fmt.Sprintf(`{"plan":{"title":"scoped","vendor_ids":%s}}`, invalid), "", identity, common.RoleAdminUser, params, fn)
			assert.Contains(t, response.Body.String(), `"success":false`)
		}
	}
	cached, err := model.GetSubscriptionPlanById(data.Data.Id)
	require.NoError(t, err)
	assert.Equal(t, model.VendorIDs{2, 5}, cached.VendorIDs)
	response = adminUserRequest("PUT", "/", `{"plan":{"title":"renamed","price_amount":5}}`, "", identity, common.RoleAdminUser, params, AdminUpdateSubscriptionPlan)
	require.Contains(t, response.Body.String(), `"success":true`)
	cached, err = model.GetSubscriptionPlanById(data.Data.Id)
	require.NoError(t, err)
	assert.Equal(t, "renamed", cached.Title)
	assert.Equal(t, float64(5), cached.PriceAmount)
	assert.Equal(t, model.VendorIDs{2, 5}, cached.VendorIDs)
	response = adminUserRequest("PUT", "/", `{"plan":{"title":"scoped","vendor_ids":[]}}`, "", identity, common.RoleAdminUser, params, AdminUpdateSubscriptionPlan)
	require.Contains(t, response.Body.String(), `"success":true`)
	cached, err = model.GetSubscriptionPlanById(data.Data.Id)
	require.NoError(t, err)
	assert.Empty(t, cached.VendorIDs)
}
