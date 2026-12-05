package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedSubscriptionResetPlan(t *testing.T, plan *SubscriptionPlan) {
	t.Helper()
	require.NoError(t, DB.Create(plan).Error)
}

func seedSubscriptionResetSub(t *testing.T, sub *UserSubscription) {
	t.Helper()
	require.NoError(t, DB.Create(sub).Error)
}

func getSubscriptionResetSub(t *testing.T, id int) UserSubscription {
	t.Helper()
	var sub UserSubscription
	require.NoError(t, DB.Where("id = ?", id).First(&sub).Error)
	return sub
}

func TestAdminResetUserSubscriptionsByPlanResetsAllActiveMatchesAndAdvancesTime(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9101,
		Title:            "Pro",
		PriceAmount:      10,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      1000,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	otherPlan := &SubscriptionPlan{
		Id:               9102,
		Title:            "Basic",
		PriceAmount:      1,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      100,
		QuotaResetPeriod: SubscriptionResetDaily,
	}
	seedSubscriptionResetPlan(t, plan)
	seedSubscriptionResetPlan(t, otherPlan)

	activeEnd := now + 30*24*3600
	expiredEnd := now - 1
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9201, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 300, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9202, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 500, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9203, UserId: 101, PlanId: otherPlan.Id, AmountTotal: 100, AmountUsed: 60, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9204, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 700, StartTime: now - 7200, EndTime: expiredEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now - 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9205, UserId: 102, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 800, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 120})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9206, UserId: 101, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 900, StartTime: now - 3600, EndTime: activeEnd, Status: "cancelled", LastResetTime: now - 3600, NextResetTime: now + 120})

	beforeReset := GetDBTimestamp()
	result, err := AdminResetUserSubscriptionsByPlan(101, plan.Id, true)
	afterReset := GetDBTimestamp()

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, plan.Id, result.PlanId)
	assert.Equal(t, 2, result.MatchedCount)
	assert.Equal(t, 2, result.ResetCount)
	assert.Equal(t, 1, result.UserCount)
	assert.Equal(t, []int{101}, result.AffectedUserIds)
	assert.True(t, result.AdvanceResetTime)

	for _, id := range []int{9201, 9202} {
		sub := getSubscriptionResetSub(t, id)
		assert.Zero(t, sub.AmountUsed)
		assert.GreaterOrEqual(t, sub.LastResetTime, beforeReset)
		assert.LessOrEqual(t, sub.LastResetTime, afterReset)
		assert.Equal(t, calcNextResetTime(time.Unix(sub.LastResetTime, 0), plan, sub.EndTime), sub.NextResetTime)
	}
	assert.EqualValues(t, 60, getSubscriptionResetSub(t, 9203).AmountUsed)
	assert.EqualValues(t, 700, getSubscriptionResetSub(t, 9204).AmountUsed)
	assert.EqualValues(t, 800, getSubscriptionResetSub(t, 9205).AmountUsed)
	assert.EqualValues(t, 900, getSubscriptionResetSub(t, 9206).AmountUsed)
}

func TestAdminResetUserSubscriptionsByPlanKeepsResetTimes(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9301,
		Title:            "Team",
		PriceAmount:      20,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      2000,
		QuotaResetPeriod: SubscriptionResetMonthly,
	}
	seedSubscriptionResetPlan(t, plan)

	lastReset := now - 86400
	nextReset := now + 86400
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9302, UserId: 201, PlanId: plan.Id, AmountTotal: 2000, AmountUsed: 1200, StartTime: now - 172800, EndTime: now + 30*24*3600, Status: "active", LastResetTime: lastReset, NextResetTime: nextReset})

	result, err := AdminResetUserSubscriptionsByPlan(201, plan.Id, false)

	require.NoError(t, err)
	assert.False(t, result.AdvanceResetTime)
	sub := getSubscriptionResetSub(t, 9302)
	assert.Zero(t, sub.AmountUsed)
	assert.Equal(t, lastReset, sub.LastResetTime)
	assert.Equal(t, nextReset, sub.NextResetTime)
}

func TestAdminResetUserSubscriptionsByPlanNoActiveMatchReturnsError(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:            9401,
		Title:         "Expired",
		PriceAmount:   10,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
	}
	seedSubscriptionResetPlan(t, plan)
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9402, UserId: 301, PlanId: plan.Id, AmountTotal: 1000, AmountUsed: 500, StartTime: now - 7200, EndTime: now - 1, Status: "active"})

	result, err := AdminResetUserSubscriptionsByPlan(301, plan.Id, true)

	require.Error(t, err)
	assert.Nil(t, result)
	assert.True(t, strings.Contains(err.Error(), "This user has no active subscription to this plan"))
}

func TestAdminResetPlanSubscriptionsResetsAllActiveUsers(t *testing.T) {
	truncateTables(t)

	now := GetDBTimestamp()
	plan := &SubscriptionPlan{
		Id:               9501,
		Title:            "Business",
		PriceAmount:      30,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		TotalAmount:      3000,
		QuotaResetPeriod: SubscriptionResetNever,
	}
	seedSubscriptionResetPlan(t, plan)

	activeEnd := now + 30*24*3600
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9502, UserId: 401, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1000, StartTime: now - 3600, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9503, UserId: 401, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1100, StartTime: now - 3500, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9504, UserId: 402, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1200, StartTime: now - 3400, EndTime: activeEnd, Status: "active", LastResetTime: now - 3600, NextResetTime: now + 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9505, UserId: 403, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1300, StartTime: now - 7200, EndTime: now - 1, Status: "active", LastResetTime: now - 3600, NextResetTime: now - 10})
	seedSubscriptionResetSub(t, &UserSubscription{Id: 9506, UserId: 404, PlanId: plan.Id, AmountTotal: 3000, AmountUsed: 1400, StartTime: now - 3600, EndTime: activeEnd, Status: "cancelled", LastResetTime: now - 3600, NextResetTime: now + 10})

	result, err := AdminResetPlanSubscriptions(plan.Id, true)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, 3, result.MatchedCount)
	assert.Equal(t, 3, result.ResetCount)
	assert.Equal(t, 2, result.UserCount)
	assert.Equal(t, []int{401, 402}, result.AffectedUserIds)
	for _, id := range []int{9502, 9503, 9504} {
		sub := getSubscriptionResetSub(t, id)
		assert.Zero(t, sub.AmountUsed)
		assert.Zero(t, sub.LastResetTime)
		assert.Zero(t, sub.NextResetTime)
	}
	assert.EqualValues(t, 1300, getSubscriptionResetSub(t, 9505).AmountUsed)
	assert.EqualValues(t, 1400, getSubscriptionResetSub(t, 9506).AmountUsed)
}

func TestAdminResetPlanSubscriptionsNoMatchSucceeds(t *testing.T) {
	truncateTables(t)

	plan := &SubscriptionPlan{
		Id:            9601,
		Title:         "Empty",
		PriceAmount:   10,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		TotalAmount:   1000,
	}
	seedSubscriptionResetPlan(t, plan)

	result, err := AdminResetPlanSubscriptions(plan.Id, true)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Zero(t, result.MatchedCount)
	assert.Zero(t, result.ResetCount)
	assert.Zero(t, result.UserCount)
	assert.Empty(t, result.AffectedUserIds)
}

func TestVendorSubscriptionPoolAndDailyReset(t *testing.T) {
	func() {
		previous := DB
		DB = nil
		defer func() { DB = previous }()
		_, err := ResolveModelVendorID("uncached")
		require.Error(t, err)
	}()
	for _, ids := range []VendorIDs{nil, {}, {2, 5}} {
		data, err := ids.Value()
		require.NoError(t, err)
		require.IsType(t, "", data)
		var scanned VendorIDs
		require.NoError(t, scanned.Scan(data))
		assert.ElementsMatch(t, ids, scanned)
	}

	truncateTables(t)
	require.NoError(t, DB.AutoMigrate(&Model{}, &SubscriptionPreConsumeRecord{}, &Vendor{}))
	rules := []Model{{ModelName: "pool-exact-tail", VendorID: 40}, {ModelName: "pool-", NameRule: NameRulePrefix, VendorID: 41}, {ModelName: "tail", NameRule: NameRuleSuffix, VendorID: 42}, {ModelName: "inner", NameRule: NameRuleContains, VendorID: 43}}
	require.NoError(t, DB.Create(&rules).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Unscoped().Delete(&rules).Error)
		RefreshPricing()
		require.NoError(t, PurgeSubscriptionPlanCache())
		require.NoError(t, DB.Where("user_id = ?", 9123).Delete(&SubscriptionPreConsumeRecord{}).Error)
	})
	RefreshPricing()
	for name, want := range map[string]int{"pool-exact-tail": 40, "pool-inner-tail": 41, "inner-tail": 42, "x-inner-y": 43, "unmatched": 0} {
		id, err := ResolveModelVendorID(name)
		require.NoError(t, err)
		assert.Equal(t, want, id, name)
	}
	require.NoError(t, DB.Model(&rules[0]).Update("vendor_id", 41).Error)
	RefreshPricing()
	vendorID, err := ResolveFirstModelVendorID("unknown", "pool-exact-tail")
	require.NoError(t, err)
	assert.Equal(t, 41, vendorID)
	now := GetDBTimestamp()
	wildcard := SubscriptionPlan{Id: 9801, Title: "all"}
	specific := SubscriptionPlan{Id: 9802, Title: "specific", VendorIDs: VendorIDs{41}, QuotaResetPeriod: SubscriptionResetDaily}
	seedSubscriptionResetPlan(t, &wildcard)
	seedSubscriptionResetPlan(t, &specific)
	sub := UserSubscription{UserId: 9123, Status: "active", PlanId: wildcard.Id, EndTime: now + 3600, AmountTotal: 100, AllowWalletOverflow: true}
	seedSubscriptionResetSub(t, &sub)
	scoped := UserSubscription{UserId: 9123, Status: "active", PlanId: specific.Id, StartTime: now - 172800, EndTime: now + 172800, AmountTotal: 2, AmountUsed: 2, NextResetTime: now + 3600}
	seedSubscriptionResetSub(t, &scoped)
	_, err = PreConsumeUserSubscription("pool-deny", 9123, "unknown", 0, 1, "pool-exact-tail")
	require.ErrorIs(t, err, ErrSubscriptionQuotaInsufficient)
	assert.Zero(t, getSubscriptionResetSub(t, sub.Id).AmountUsed)
	overflow, err := UserActiveSubscriptionsAllowWalletOverflowForModel(9123, "pool-exact-tail")
	require.NoError(t, err)
	assert.False(t, overflow)
	overflow, err = UserActiveSubscriptionsAllowWalletOverflowForModel(9123, "inner-tail")
	require.NoError(t, err)
	assert.True(t, overflow)
	res, err := PreConsumeUserSubscription("pool-wildcard", 9123, "inner-tail", 0, 1)
	require.NoError(t, err)
	assert.Equal(t, sub.Id, res.UserSubscriptionId)
	require.NoError(t, DB.Model(&scoped).Update("next_reset_time", now-1).Error)
	res, err = PreConsumeUserSubscription("pool-reset", 9123, "pool-exact-tail", 0, 1)
	require.NoError(t, err)
	assert.Equal(t, scoped.Id, res.UserSubscriptionId)
	assert.EqualValues(t, 1, res.AmountUsedAfter)
	require.NoError(t, DB.Model(&sub).Update("end_time", now-1).Error)
	_, err = PreConsumeUserSubscription("pool-uncovered", 9123, "inner-tail", 0, 1)
	require.ErrorIs(t, err, ErrNoSubscriptionForModel)
}

func TestSubscriptionPoolWithoutModelMetadata(t *testing.T) {
	useScheduledChannelDatabase(t)
	tables := []any{&SubscriptionPlan{}, &UserSubscription{}, &SubscriptionPreConsumeRecord{}}
	require.NoError(t, DB.AutoMigrate(tables...))
	t.Cleanup(func() { assert.NoError(t, DB.Migrator().DropTable(tables...)) })

	const userID = 123
	now := GetDBTimestamp()
	scoped := SubscriptionPlan{Title: "expired", VendorIDs: VendorIDs{42}}
	seedSubscriptionResetPlan(t, &scoped)
	seedSubscriptionResetSub(t, &UserSubscription{UserId: userID, PlanId: scoped.Id, Status: "active", EndTime: now - 1})

	active, err := HasActiveUserSubscriptionForModel(userID, "uncached")
	require.NoError(t, err)
	assert.False(t, active)
	overflow, err := UserActiveSubscriptionsAllowWalletOverflowForModel(userID, "uncached")
	require.NoError(t, err)
	assert.True(t, overflow)
	_, err = PreConsumeUserSubscription("no-sub", userID, "uncached", 0, 1)
	require.ErrorIs(t, err, ErrNoSubscriptionForModel)

	wildcard := SubscriptionPlan{Title: "all models"}
	seedSubscriptionResetPlan(t, &wildcard)
	sub := UserSubscription{UserId: userID, PlanId: wildcard.Id, Status: "active", EndTime: now + 3600, AmountTotal: 10}
	seedSubscriptionResetSub(t, &sub)

	active, err = HasActiveUserSubscriptionForModel(userID, "uncached")
	require.NoError(t, err)
	assert.True(t, active)
	overflow, err = UserActiveSubscriptionsAllowWalletOverflowForModel(userID, "uncached")
	require.NoError(t, err)
	assert.False(t, overflow)
	result, err := PreConsumeUserSubscription("wildcard", userID, "uncached", 0, 1)
	require.NoError(t, err)
	assert.Equal(t, sub.Id, result.UserSubscriptionId)
	assert.EqualValues(t, 1, result.AmountUsedAfter)
}
