package service

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testInsightsCostUsageMigration(t *testing.T, db, logDB *gorm.DB) {
	t.Helper()
	type previousUsage struct {
		Id                 uint   `gorm:"primaryKey"`
		Month              string `gorm:"type:varchar(7);not null;uniqueIndex:idx_insights_cmu_key,priority:1"`
		AccountKey         string `gorm:"type:varchar(64);not null;uniqueIndex:idx_insights_cmu_key,priority:2"`
		UserId             int    `gorm:"not null;uniqueIndex:idx_insights_cmu_key,priority:3"`
		Source             string `gorm:"type:varchar(16);not null;default:'newapi';uniqueIndex:idx_insights_cmu_key,priority:4"`
		RequestCount       int64
		Tokens             int64
		PlatformCostMicros int64
		UpdatedAt          int64
	}
	usage := model.InsightsCostMonthlyUserUsage{}
	require.NoError(t, db.Table(usage.TableName()).AutoMigrate(&previousUsage{}))
	archive := previousUsage{
		Month: "2026-07", AccountKey: "sub2api:1", UserId: 1, Source: model.InsightsSourceSub2API,
		RequestCount: 2, Tokens: 10, PlatformCostMicros: 3_000_000, UpdatedAt: 42,
	}
	require.NoError(t, db.Table(usage.TableName()).Create(&archive).Error)
	august := time.Date(2026, time.August, 1, 0, 0, 0, 0, insightsLocation)
	snapshot := previousUsage{
		Month: "2026-08", AccountKey: "channel:1", UserId: 1, Source: model.InsightsSourceNewAPI,
		RequestCount: 2, Tokens: 10, UpdatedAt: august.Unix() + 10,
	}
	require.NoError(t, db.Table(usage.TableName()).Create(&snapshot).Error)
	for range 2 {
		require.NoError(t, model.MigrateInsightsCostUsage(db))
	}
	require.NoError(t, db.Take(&usage, archive.Id).Error)
	assert.Equal(t, model.InsightsCostMonthlyUserUsage{
		Id: archive.Id, StatDate: "2026-07-01", Month: archive.Month, AccountKey: archive.AccountKey,
		UserId: archive.UserId, Source: archive.Source, RequestCount: archive.RequestCount,
		Tokens: archive.Tokens, PlatformCostMicros: archive.PlatformCostMicros, UpdatedAt: archive.UpdatedAt,
	}, usage)
	day := model.InsightsCostMonthlyUserUsage{
		StatDate: "2026-07-01", Month: "2026-07", AccountKey: "channel:1", UserId: 1, Source: model.InsightsSourceNewAPI,
	}
	require.NoError(t, db.Create(&day).Error)
	day.Id, day.StatDate = 0, "2026-07-02"
	require.NoError(t, db.Create(&day).Error)
	day.Id = 0
	require.ErrorIs(t, db.Create(&day).Error, gorm.ErrDuplicatedKey)

	// An overlapping log is already in the monthly snapshot. A later log must add to it.
	logs := []model.Log{
		{ChannelId: 1, UserId: 1, Type: model.LogTypeConsume, CreatedAt: snapshot.UpdatedAt, PromptTokens: 5},
		{ChannelId: 1, UserId: 1, Type: model.LogTypeConsume, CreatedAt: snapshot.UpdatedAt + 1, PromptTokens: 7},
	}
	require.NoError(t, logDB.Create(&logs).Error)
	ctx := context.Background()
	require.NoError(t, rollupInsightsCosts(ctx, db, logDB, august.AddDate(0, 0, 1)))
	rows, err := loadCostUsage(ctx, "2026-08", "2026-08", true)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 3, rows[0].RequestCount)
	assert.EqualValues(t, 17, rows[0].Tokens)
	require.NoError(t, logDB.Delete(&logs).Error)
	require.NoError(t, db.Migrator().DropTable(&usage))
}

func testInsightsCosts(t *testing.T, db, logDB *gorm.DB) {
	ctx := context.Background()
	august := time.Date(2026, time.August, 1, 0, 0, 0, 0, insightsLocation)
	now := august.AddDate(0, 0, 15)
	users := []model.User{
		{Username: "cost-owner", AffCode: "cost-owner", DisplayName: "Cost Owner", Department: "Owners", Status: common.UserStatusEnabled},
		{Username: "cost-caller", AffCode: "cost-caller", Department: "Callers"},
	}
	require.NoError(t, db.Create(&users).Error)
	channels := []model.Channel{
		{Name: "Alpha CPR", Type: constant.ChannelTypeOpenAI, Key: "channel-credential",
			OtherInfo: `{"cpr_telemetry":{"status":"ready","plan_type_display":"Pro","weekly_used_percent":27.5,"proxy_name":"west","account_notes":"private-notes","account_email":"private-email","account_id":"private-id","error_message":"private-error"},"link_token":"private-token"}`},
		{Name: "Beta", Type: constant.ChannelTypeDeepSeek, Status: common.ChannelStatusManuallyDisabled},
		{Name: "Spare", Type: constant.ChannelTypeAnthropic},
	}
	require.NoError(t, db.Create(&channels).Error)
	alpha, beta, spare := model.InsightsChannelAccountKey(channels[0].Id), model.InsightsChannelAccountKey(channels[1].Id), model.InsightsChannelAccountKey(channels[2].Id)
	archive := model.InsightsCostAccount{
		AccountKey: "sub2api:24", Name: "Retired", Platform: "openai", AuthType: "oauth", Status: "archived", IsArchived: true, DeletedMonth: "2026-07",
	}
	require.NoError(t, db.Create(&archive).Error)
	archivedUsage := model.InsightsCostMonthlyUserUsage{
		StatDate: "2026-07-01", Month: "2026-07", Source: model.InsightsSourceSub2API, AccountKey: archive.AccountKey, UserId: users[1].Id,
		RequestCount: 2, Tokens: 30, PlatformCostMicros: 9_000_000, UpdatedAt: 42,
	}
	require.NoError(t, db.Create(&archivedUsage).Error)
	duplicateAccount, duplicateUsage := archive, archivedUsage
	duplicateAccount.Id, duplicateUsage.Id = 0, 0
	require.ErrorIs(t, db.Create(&duplicateAccount).Error, gorm.ErrDuplicatedKey)
	require.ErrorIs(t, db.Create(&duplicateUsage).Error, gorm.ErrDuplicatedKey)

	save := func(key, month, payment string, actual *string) error {
		t.Helper()
		return SaveCostAccountMonth(ctx, SaveCostAccountMonthInput{
			AccountKey: key, Month: month, PaymentMethod: payment, ActualCost: actual,
			ContributorUserID: users[0].Id, ActorUserID: users[0].Id,
		})
	}
	require.NoError(t, save(alpha, "2026-06", "subscription", new("200")))
	require.NoError(t, save(alpha, "2026-07", "payg", nil))
	require.NoError(t, save(beta, "2026-08", "other", nil))
	require.NoError(t, StopCostAccountAfterMonth(ctx, beta, "2026-06", users[0].Id))
	stopped, err := getCostDashboard(ctx, CostFilter{Search: beta, Month: "2026-08"}, now)
	require.NoError(t, err)
	require.Len(t, stopped.Accounts.Items, 1)
	assert.False(t, stopped.Accounts.Items[0].Registered)
	var laterDrafts int64
	require.NoError(t, db.Model(&model.InsightsCostAccountMonth{}).
		Where("account_key = ? AND month > ?", beta, "2026-07").Count(&laterDrafts).Error)
	assert.Zero(t, laterDrafts)
	require.NoError(t, save(beta, "2026-08", "other", new("0.0")))
	require.ErrorIs(t, StopCostAccountAfterMonth(ctx, beta, "2026-07", users[0].Id), ErrCostStopConflict)
	require.NoError(t, save(archive.AccountKey, "2026-07", "subscription", new("6.50")))
	require.ErrorIs(t, save(archive.AccountKey, "2026-08", "subscription", nil), ErrCostDeletedAccount)
	for range 2 {
		require.NoError(t, db.AutoMigrate(&model.InsightsCostAccount{}, &model.InsightsCostAccountMonth{}, &model.InsightsCostMonthlyUserUsage{}))
	}
	require.ErrorIs(t, db.Create(&model.InsightsCostAccountMonth{
		AccountKey: alpha, Month: "2026-06",
	}).Error, gorm.ErrDuplicatedKey)

	logs := []model.Log{
		{CreatedAt: august.Unix() - 1, ChannelId: channels[0].Id, Type: model.LogTypeConsume, UserId: users[1].Id, Quota: 500_000},
		{CreatedAt: august.Unix(), ChannelId: channels[0].Id, Type: model.LogTypeConsume, UserId: users[1].Id, Quota: 3_000_000,
			PromptTokens: 10, CompletionTokens: 3, Other: `{"usage_semantic":"anthropic","cache_tokens":5,"cache_creation_tokens":2}`},
		{CreatedAt: august.Unix() + 1, ChannelId: channels[0].Id, Type: model.LogTypeConsume, Quota: 2_000_000, PromptTokens: 5},
		{CreatedAt: august.Unix(), ChannelId: channels[1].Id, Type: model.LogTypeConsume, UserId: users[1].Id, Quota: 1_500_000, PromptTokens: 10},
		{CreatedAt: august.Unix(), ChannelId: channels[2].Id, Type: model.LogTypeConsume, Quota: 4_500_000},
		{CreatedAt: august.Unix(), ChannelId: channels[0].Id, Type: model.LogTypeError, Quota: 5_000_000},
		{CreatedAt: august.Unix(), Type: model.LogTypeConsume, Quota: 5_000_000},
	}
	require.NoError(t, logDB.Create(&logs).Error)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500_000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	require.NoError(t, rollupInsights(ctx, now))
	require.NoError(t, rollupInsights(ctx, now.Add(time.Minute)))
	var persistedArchive model.InsightsCostMonthlyUserUsage
	require.NoError(t, db.Take(&persistedArchive, archivedUsage.Id).Error)
	assert.Equal(t, archivedUsage, persistedArchive)
	var julyUsage model.InsightsCostMonthlyUserUsage
	require.NoError(t, db.Where("month = ? AND account_key = ? AND source = ?", "2026-07", alpha, model.InsightsSourceNewAPI).Take(&julyUsage).Error)
	assert.EqualValues(t, 1_000_000, julyUsage.PlatformCostMicros)

	dashboard := func(filter CostFilter) CostDashboard {
		t.Helper()
		result, err := getCostDashboard(ctx, filter, now)
		require.NoError(t, err)
		return result
	}
	alphaFilter := CostFilter{Search: alpha}
	result := dashboard(alphaFilter)
	require.Len(t, result.Accounts.Items, 1)
	item := result.Accounts.Items[0]
	assert.True(t, result.InProgress)
	assert.True(t, item.Registered)
	assert.True(t, item.Inherited)
	assert.Equal(t, "2026-07", item.ConfigurationMonth)
	assert.Equal(t, "payg", item.PaymentMethod)
	require.NotNil(t, item.Contributor)
	assert.Equal(t, users[0].Id, item.Contributor.ID)
	assert.Nil(t, item.ActualCost)
	assert.Nil(t, item.Savings)
	assert.Equal(t, new("200.00"), item.PreviousActualCost)
	assert.Equal(t, "2026-06", item.PreviousActualCostMonth)
	assert.Equal(t, "cpr", item.AuthType)
	assert.Equal(t, &CostCPRTelemetry{"ready", "Pro", new(27.5), "west"}, item.CPRTelemetry)
	encoded, err := common.Marshal(result)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "channel-credential")
	assert.NotContains(t, string(encoded), "private-")
	assert.Equal(t, CostSummary{1, 2, "13.00", "0.00", "3.00", 1, 2}, result.Summary)
	spending, err := getDepartmentDetails(ctx, InsightsFilter{}, "", now.AddDate(0, 1, 0))
	require.NoError(t, err)
	require.Len(t, spending.MonthlyActualCost, 4)
	spendingJSON, err := common.Marshal(spending.MonthlyActualCost[2:])
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"month":"2026-08","actual_cost":0,"platform_cost":13,"completeness":0.5},
		{"month":"2026-09","actual_cost":null,"platform_cost":0,"completeness":0}
	]`, string(spendingJSON))

	require.NoError(t, save(alpha, "2026-08", "payg", new("012.0")))
	result = dashboard(alphaFilter)
	item = result.Accounts.Items[0]
	assert.Equal(t, new("12.00"), item.ActualCost)
	assert.Equal(t, new("-2.00"), item.Savings)
	assert.Equal(t, CostSummary{1, 2, "13.00", "12.00", "1.00", 2, 2}, result.Summary)
	assert.Equal(t, []CostUsageDepartment{
		{"Callers", "Callers", 2, 30, "9.00"}, {insightsUnassigned, "未分配", 1, 5, "4.00"},
	}, result.UsageDepartments)
	assert.Equal(t, []CostDepartmentFlow{
		{"Owners", "Owners", "Callers", "Callers", "9.00"}, {"Owners", "Owners", insightsUnassigned, "未分配", "4.00"},
	}, result.Flows)
	assert.Equal(t, []CostContributionDepartment{{"Owners", "Owners", 3, 35, result.Summary}}, result.ContributionDepartments)
	assert.Equal(t, []CostTrendPoint{
		{"2026-06", "0.00", "200.00", "-200.00", 1, 1},
		{"2026-07", "10.00", "6.50", "2.50", 1, 2},
		{"2026-08", "13.00", "12.00", "1.00", 2, 2},
	}, result.Trend)

	require.NoError(t, db.Model(&users[0]).Update("department", "New Owners").Error)
	require.NoError(t, db.Model(&users[1]).Update("department", "New Callers").Error)
	result = dashboard(CostFilter{Department: "New Owners", Platform: "openai", Month: "2026-07"})
	assert.False(t, result.InProgress)
	assert.Equal(t, "6.50", result.Summary.ActualCost)
	require.Len(t, result.ContributionDepartments, 1)
	assert.Equal(t, "New Owners", result.ContributionDepartments[0].ID)
	assert.Equal(t, []CostDepartmentFlow{{"New Owners", "New Owners", "New Callers", "New Callers", "10.00"}}, result.Flows)
	assert.Zero(t, dashboard(CostFilter{Department: "Owners"}).Summary.TotalAccounts)
	details, err := getDepartmentDetails(ctx, InsightsFilter{Departments: []string{"New Owners"}}, "", now)
	require.NoError(t, err)
	assert.Equal(t, []MonthlyActualCostPoint{
		{"2026-06", new(200.0), "0.00", 1}, {"2026-07", new(6.50), "10.00", .5}, {"2026-08", new(12.0), "13.00", 1},
	}, details.MonthlyActualCost)

	t.Run("table filters and pagination", func(t *testing.T) {
		tests := []struct {
			filter CostFilter
			keys   []string
		}{
			{CostFilter{Search: " ALPHA "}, []string{alpha}},
			{CostFilter{Search: strconv.Itoa(channels[1].Id), Status: "disabled"}, []string{beta}},
			{CostFilter{Contributor: "cost owner", Month: "2026-07"}, []string{alpha, archive.AccountKey}},
			{CostFilter{Payment: "other"}, []string{beta}},
			{CostFilter{Status: "archived"}, []string{archive.AccountKey}},
			{CostFilter{Completeness: "completed"}, []string{alpha, beta}},
			{CostFilter{Completeness: "missing", Month: "2026-07"}, []string{alpha}},
			{CostFilter{Registration: "unregistered", Platform: "anthropic"}, []string{spare}},
			{CostFilter{Registration: "registered"}, []string{alpha, beta}},
			{CostFilter{Department: "New Owners", Platform: "openai", Registration: "registered"}, []string{alpha}},
		}
		for _, tc := range tests {
			page := dashboard(tc.filter).Accounts
			keys := make([]string, 0, len(page.Items))
			for _, item := range page.Items {
				keys = append(keys, item.AccountKey)
			}
			assert.ElementsMatch(t, tc.keys, keys, "%+v", tc.filter)
		}
		page := dashboard(CostFilter{Page: 2, PageSize: 1}).Accounts
		require.Len(t, page.Items, 1)
		assert.Equal(t, beta, page.Items[0].AccountKey)
		assert.Equal(t, 4, page.Total)
		assert.Equal(t, 4, page.Pages)
		assert.Equal(t, 100, dashboard(CostFilter{PageSize: 500}).Accounts.PageSize)
	})

	require.ErrorIs(t, StopCostAccountAfterMonth(ctx, alpha, "2026-06", users[0].Id), ErrCostStopConflict)
	require.NoError(t, StopCostAccountAfterMonth(ctx, beta, "2026-08", users[0].Id))
	september, err := getCostDashboard(ctx, CostFilter{Search: beta}, now.AddDate(0, 1, 0))
	require.NoError(t, err)
	require.Len(t, september.Accounts.Items, 1)
	assert.False(t, september.Accounts.Items[0].Registered)
	assert.Equal(t, new("0.00"), september.Accounts.Items[0].PreviousActualCost)
	assert.Equal(t, 1, september.Summary.TotalAccounts)

	for _, amount := range []string{"", "-1", "1e1", "1.234", "92233720368547758.08"} {
		require.ErrorIs(t, save(alpha, "2026-08", "payg", &amount), ErrInvalidInsightsFilter)
	}
	require.ErrorIs(t, save(alpha, "2026-05", "payg", nil), ErrInvalidInsightsFilter)
	require.ErrorIs(t, save(alpha, "2999-05", "payg", nil), ErrInvalidInsightsFilter)
	require.ErrorIs(t, save(alpha, "2026-08", "invalid", nil), ErrInvalidInsightsFilter)
	require.ErrorIs(t, save("channel:999999", "2026-08", "payg", nil), ErrCostAccountNotFound)
	require.ErrorIs(t, SaveCostAccountMonth(ctx, SaveCostAccountMonthInput{
		AccountKey: alpha, Month: "2026-08", PaymentMethod: "payg", ContributorUserID: 999999,
	}), ErrCostContributorNotFound)

	require.NoError(t, channels[0].Delete())
	item = dashboard(alphaFilter).Accounts.Items[0]
	assert.True(t, item.IsArchived)
	assert.Equal(t, "archived", item.Status)
	assert.NotEmpty(t, item.DeletedMonth)
	assert.Equal(t, new("12.00"), item.ActualCost)
	assert.Nil(t, item.CPRTelemetry)
	assert.Nil(t, item.ChannelID)

	deleted, err := model.BatchDeleteChannels([]int{channels[2].Id})
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)
	page := dashboard(CostFilter{Search: spare}).Accounts
	require.Len(t, page.Items, 1)
	assert.True(t, page.Items[0].IsArchived)
	assert.False(t, page.Items[0].Registered)
	assert.Equal(t, "Spare", page.Items[0].Name)
	assert.Equal(t, "anthropic", page.Items[0].Platform)
	assert.Equal(t, "apikey", page.Items[0].AuthType)
	require.NoError(t, save(spare, "2026-08", "other", nil))
	deleted, err = model.DeleteDisabledChannel()
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)
	for _, key := range []string{beta, spare} {
		page := dashboard(CostFilter{Search: key}).Accounts
		require.Len(t, page.Items, 1)
		assert.True(t, page.Items[0].IsArchived)
		assert.True(t, page.Items[0].Registered)
	}

	// Retain the earlier days while updating the same month's total.
	assert.Equal(t, "22.00", dashboard(CostFilter{Month: "2026-08"}).Summary.PlatformCost)
	cutoff := august.AddDate(0, 0, 1)
	require.NoError(t, logDB.Where("created_at < ?", cutoff.Unix()).Delete(&model.Log{}).Error)
	require.NoError(t, logDB.Create(&model.Log{
		CreatedAt: cutoff.Unix(), ChannelId: channels[1].Id, Type: model.LogTypeConsume, Quota: 500_000,
	}).Error)
	require.NoError(t, rollupInsights(ctx, now.Add(2*time.Minute)))
	assert.Equal(t, "23.00", dashboard(CostFilter{Month: "2026-08"}).Summary.PlatformCost)
	require.NoError(t, rollupInsights(ctx, now.AddDate(0, 1, 0)))
	assert.Equal(t, "23.00", dashboard(CostFilter{Month: "2026-08"}).Summary.PlatformCost)
	var kept model.InsightsCostMonthlyUserUsage
	require.NoError(t, db.Take(&kept, julyUsage.Id).Error)
	assert.Equal(t, julyUsage, kept)
	kept = model.InsightsCostMonthlyUserUsage{}
	require.NoError(t, db.Where("month = ? AND account_key = ? AND user_id = ?", "2026-08", alpha, users[1].Id).Take(&kept).Error)
	assert.EqualValues(t, 6_000_000, kept.PlatformCostMicros)
}
