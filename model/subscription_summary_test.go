package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestBuildSubscriptionSummariesAttachesPlanMetadata(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&SubscriptionPlan{}, &UserSubscription{}))

	prevDB := DB
	DB = db
	t.Cleanup(func() { DB = prevDB })

	plan := SubscriptionPlan{
		Id:               10,
		Title:            "DeepSeek模型订阅-10额度",
		Subtitle:         "DeepSeek 每日 $10 额度",
		VendorIDs:        VendorIDs{2},
		QuotaResetPeriod: SubscriptionResetDaily,
		SortOrder:        41,
		TotalAmount:      5000000,
		Enabled:          true,
	}
	require.NoError(t, db.Create(&plan).Error)

	summaries := buildSubscriptionSummaries([]UserSubscription{
		{Id: 101, UserId: 7, PlanId: 10, Status: "active", AmountTotal: 5000000, AmountUsed: 1250000},
		{Id: 102, UserId: 7, PlanId: 999, Status: "active", AmountTotal: 500000, AmountUsed: 0},
	})

	require.Len(t, summaries, 2)
	require.NotNil(t, summaries[0].Plan)
	require.Equal(t, 10, summaries[0].Plan.Id)
	require.Equal(t, "DeepSeek模型订阅-10额度", summaries[0].Plan.Title)
	require.Equal(t, "DeepSeek 每日 $10 额度", summaries[0].Plan.Subtitle)
	require.Equal(t, VendorIDs{2}, summaries[0].Plan.VendorIDs)
	require.Equal(t, SubscriptionResetDaily, summaries[0].Plan.QuotaResetPeriod)
	require.Equal(t, 41, summaries[0].Plan.SortOrder)
	require.Nil(t, summaries[1].Plan)
}
