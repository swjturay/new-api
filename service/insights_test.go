package service

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Optional server DSNs must name empty, isolated main and log databases.
func TestInsightsRollupAndDepartmentAnalytics(t *testing.T) {
	for _, dialect := range []struct {
		name, mainEnv, logEnv string
		open                  func(string) gorm.Dialector
	}{
		{"sqlite", "", "", sqlite.Open},
		{"mysql", "TEST_INSIGHTS_MYSQL_DSN", "TEST_INSIGHTS_MYSQL_LOG_DSN", mysql.Open},
		{"postgres", "TEST_INSIGHTS_POSTGRES_DSN", "TEST_INSIGHTS_POSTGRES_LOG_DSN", postgres.Open},
	} {
		t.Run(dialect.name, func(t *testing.T) {
			dsn, logDSN := ":memory:", ":memory:"
			if dialect.mainEnv != "" {
				dsn, logDSN = os.Getenv(dialect.mainEnv), os.Getenv(dialect.logEnv)
				if dsn == "" || logDSN == "" {
					t.Skipf("isolated main and log database DSNs required (%s and %s)", dialect.mainEnv, dialect.logEnv)
				}
				require.NotEqual(t, dsn, logDSN)
			}
			db, logDB := insightsTestDB(t, dialect.open(dsn)), insightsTestDB(t, dialect.open(logDSN))
			oldDB, oldLogDB := model.DB, model.LOG_DB
			oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
			databaseType := common.DatabaseType(dialect.name)
			model.DB, model.LOG_DB = db, logDB
			common.SetDatabaseTypes(databaseType, databaseType)
			t.Cleanup(func() {
				model.DB, model.LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMainType, oldLogType)
			})
			versionQuery := "select version()"
			if dialect.name == "sqlite" {
				versionQuery = "select sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("%s: %s", dialect.name, version)

			// First migrate a fresh database, then exercise the additive
			// migration on a Phase 1 schema with existing users and logs.
			for range 2 {
				require.NoError(t, db.AutoMigrate(&model.InsightsCostAccount{}, &model.InsightsCostAccountMonth{}))
				require.NoError(t, model.MigrateInsightsCostUsage(db))
			}
			require.NoError(t, db.Migrator().DropTable(&model.InsightsCostAccount{}, &model.InsightsCostAccountMonth{}, &model.InsightsCostMonthlyUserUsage{}))
			require.NoError(t, db.AutoMigrate(&model.InsightsUserModelDaily{}))
			require.NoError(t, db.AutoMigrate(&model.InsightsUserModelDaily{}))
			assertInsightsModelWidth(t, db, 255)
			require.NoError(t, db.Migrator().DropTable(&model.InsightsUserModelDaily{}))
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.SystemTaskLock{}, &model.SystemTask{}, &model.Channel{}, &model.Ability{}))
			require.NoError(t, logDB.AutoMigrate(&model.Log{}))
			t.Run("upgrade monthly cost usage", func(t *testing.T) { testInsightsCostUsageMigration(t, db, logDB) })
			testInsightsRollupAndQueries(t, db, logDB)
			t.Run("costs", func(t *testing.T) { testInsightsCosts(t, db, logDB) })
		})
	}
}

func insightsTestDB(t *testing.T, dialect gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialect, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), TranslateError: true})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, pool.Close()) })
	return db
}

func assertInsightsModelWidth(t *testing.T, db *gorm.DB, width int64) {
	t.Helper()
	columns, err := db.Migrator().ColumnTypes(&model.InsightsUserModelDaily{})
	require.NoError(t, err)
	for _, column := range columns {
		if column.Name() == "model_name" {
			length, ok := column.Length()
			require.True(t, ok)
			assert.Equal(t, width, length)
			return
		}
	}
	t.Fatal("model_name column is missing")
}

func testInsightsRollupAndQueries(t *testing.T, db, logDB *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	july := time.Date(2026, 7, 31, 23, 59, 59, 0, insightsLocation)
	august := july.Add(time.Second)
	now := august.Add(24*time.Hour + 5*time.Minute)
	users := []model.User{
		{Username: "alice", DisplayName: "Alice", AffCode: "alice", Department: "Research", CreatedAt: july.Unix()},
		{Username: "bob", AffCode: "bob", Department: "  ", Status: common.UserStatusDisabled, CreatedAt: august.Unix()},
		{Username: "ina", AffCode: "ina", Department: "Research", CreatedAt: august.Unix()},
		{Username: "deleted", AffCode: "deleted", Department: "Research", CreatedAt: july.Unix()},
	}
	require.NoError(t, db.Create(&users).Error)
	require.NoError(t, db.Delete(&users[3]).Error)

	logs := []model.Log{
		{UserId: users[0].Id, CreatedAt: july.Unix(), ModelName: "gpt-5", Type: model.LogTypeConsume, PromptTokens: 100, CompletionTokens: 10, Quota: 12,
			Other: `{"cache_tokens":40,"cache_creation_tokens":20,"cache_write_tokens":20,"frt":50}`, UseTime: 3},
		{UserId: users[1].Id, CreatedAt: august.Unix(), ModelName: "claude-sonnet", Type: model.LogTypeConsume, PromptTokens: 10, CompletionTokens: 10,
			Other: `{"usage_semantic":"anthropic","cache_tokens":15,"cache_creation_tokens_5m":3,"cache_creation_tokens_1h":2,"frt":400}`, IsStream: true, UseTime: 2},
		{UserId: users[1].Id, CreatedAt: august.Unix(), ModelName: "claude-sonnet", Type: model.LogTypeError},
		{UserId: users[1].Id, CreatedAt: august.Unix(), ModelName: "claude-sonnet", Type: model.LogTypeRefund},
	}
	require.NoError(t, logDB.Create(&logs).Error)
	require.NoError(t, db.AutoMigrate(&model.InsightsUserModelDaily{}))

	// Recreate the previous Phase 2 width, retaining its indexes, then
	// exercise an upgrade with a historical archive row already present.
	type oldModelNameWidth struct {
		ModelName string `gorm:"type:varchar(128);not null"`
	}
	archiveTable := (model.InsightsUserModelDaily{}).TableName()
	require.NoError(t, db.Table(archiveTable).Migrator().AlterColumn(&oldModelNameWidth{}, "ModelName"))
	assertInsightsModelWidth(t, db, 128)
	// Field names are ambiguous when a column participates in multiple indexes.
	indexNames := []string{
		"idx_insights_umd_key",
		"idx_insights_umd_source_date",
		"idx_insights_user_model_daily_model_name",
		"idx_insights_user_model_daily_user_id",
	}
	daily := &model.InsightsUserModelDaily{}
	migrator := db.Migrator()
	for _, name := range indexNames {
		if !migrator.HasIndex(daily, name) {
			require.NoError(t, migrator.CreateIndex(daily, name))
		}
	}
	archive := model.InsightsUserModelDaily{
		StatDate: "2026-07-31", UserId: users[0].Id, ModelName: "gpt-5", Source: model.InsightsSourceSub2API, Platform: "openai",
		UsageCount: 1, InputTokens: 20, CacheCreationTokens: 10, CacheReadTokens: 10, OutputTokens: 10, UpdatedAt: 42,
	}
	require.NoError(t, db.Create(&archive).Error)
	for range 2 {
		require.NoError(t, db.AutoMigrate(daily, &model.InsightsCostAccount{}, &model.InsightsCostAccountMonth{}))
		require.NoError(t, model.MigrateInsightsCostUsage(db))
		for _, name := range indexNames {
			require.True(t, migrator.HasIndex(daily, name), "%s", name)
		}
	}
	assertInsightsModelWidth(t, db, 255)
	duplicate := archive
	duplicate.Id = 0
	require.ErrorIs(t, db.Create(&duplicate).Error, gorm.ErrDuplicatedKey)

	require.NoError(t, rollupInsights(ctx, now))
	var first, second model.InsightsUserModelDaily
	require.NoError(t, db.Where("source = ? AND stat_date = ?", model.InsightsSourceNewAPI, "2026-07-31").Take(&first).Error)
	require.NoError(t, db.Where("source = ? AND stat_date = ?", model.InsightsSourceNewAPI, "2026-08-01").Take(&second).Error)
	assert.EqualValues(t, 40, first.InputTokens)
	assert.EqualValues(t, 20, first.CacheCreationTokens)
	assert.EqualValues(t, 40, first.CacheReadTokens)
	assert.EqualValues(t, 12, first.QuotaUsed)
	assert.EqualValues(t, 3000, first.DurationSumMs)
	assert.Zero(t, first.FirstTokenSamples)
	assert.EqualValues(t, 1, second.SuccessCount)
	assert.EqualValues(t, 1, second.FailureCount)
	assert.EqualValues(t, 1, second.UsageCount)
	assert.EqualValues(t, 10, second.InputTokens)
	assert.EqualValues(t, 5, second.CacheCreationTokens)
	assert.EqualValues(t, 15, second.CacheReadTokens)
	assert.EqualValues(t, 400, second.FirstTokenSumMs)
	assert.EqualValues(t, 1, second.TpotSamples)
	assert.InDelta(t, 1600.0/9, second.TpotSumMs, 1e-10)

	deletedUsage := model.InsightsUserModelDaily{StatDate: "2026-08-01", Source: model.InsightsSourceSub2API, UserId: users[3].Id, ModelName: "o3", InputTokens: 999}
	require.NoError(t, db.Create(&deletedUsage).Error)
	bootstrap, err := GetInsightsBootstrap(ctx, false)
	require.NoError(t, err)
	assert.Equal(t, "Asia/Shanghai", bootstrap.Timezone)
	assert.True(t, bootstrap.CanViewInsights)
	assert.False(t, bootstrap.IsAdmin)
	assert.Equal(t, insightsArchiveCoverage{"2026-07-31", "2026-08-01", true}, bootstrap.Coverage)
	assert.Contains(t, bootstrap.Departments, insightsOption{"__unassigned__", "未分配"})
	assert.Contains(t, bootstrap.Models, insightsModel{"claude-sonnet", "claude-sonnet", "anthropic"})

	filter := InsightsFilter{From: "2026-07-31", To: "2026-08-31", Granularity: "week"}
	overview, err := getDepartmentOverview(ctx, filter, now)
	require.NoError(t, err)
	assert.EqualValues(t, 3, overview.Summary.NaturalDays)
	assert.EqualValues(t, 3, overview.Summary.TotalMembers)
	assert.EqualValues(t, 2, overview.Summary.ActiveMembers)
	assert.EqualValues(t, 3, overview.Summary.RequestCount)
	assert.EqualValues(t, 200, overview.Summary.TotalTokens)
	assert.EqualValues(t, 30, overview.Summary.OutputTokens)
	assert.InDelta(t, 200.0/3, *overview.Summary.DailyAvgTokens, 1e-10)
	assert.InDelta(t, 200.0/9, *overview.Summary.DailyPerCapitaTokens, 1e-10)
	assert.InDelta(t, .15, *overview.Summary.OutputTokenRatio, 1e-10)
	assert.InDelta(t, 65.0/170, *overview.Summary.CacheHitRate, 1e-10)
	assert.Equal(t, []insightsGrowth{{"2026-07", 1}, {"2026-08", 3}}, overview.UserGrowth)
	assert.Equal(t, []insightsMemberDistribution{{"Research", "Research", 2}, {"__unassigned__", "未分配", 1}}, overview.MemberDistribution)
	require.Len(t, overview.Series, 1)
	assert.Equal(t, "2026-07-27", overview.Series[0].Bucket)
	assert.Len(t, overview.Series[0].Departments, 2)

	filter.To = "2026-08-02"
	details, err := getDepartmentDetails(ctx, filter, "", now)
	require.NoError(t, err)
	require.Len(t, details.DepartmentPareto, 2)
	assert.Equal(t, "Research", details.DepartmentPareto[0].ID)
	assert.Equal(t, .8, details.DepartmentPareto[0].Ratio)
	assert.Equal(t, .8, details.DepartmentPareto[0].CumulativeRatio)
	assert.Equal(t, 1.0, details.DepartmentPareto[1].CumulativeRatio)
	require.Len(t, details.MemberPareto, 2)
	assert.Equal(t, "Alice", details.MemberPareto[0].Name)
	assert.Equal(t, .8, details.MemberPareto[0].CumulativeRatio)
	assert.Equal(t, "bob", details.MemberPareto[1].Name)
	assert.Equal(t, 1.0, details.MemberPareto[1].CumulativeRatio)
	assert.NotNil(t, details.MonthlyActualCost)
	assert.Len(t, details.MonthlyActualCost, 3)

	filter.Models = []string{"gpt-5"}
	details, err = getDepartmentDetails(ctx, filter, "claude-sonnet", now)
	require.NoError(t, err)
	require.Len(t, details.MemberPareto, 1)
	assert.EqualValues(t, 160, details.MemberPareto[0].Tokens)
	assert.Equal(t, []insightsModelTokens{{"gpt-5", "gpt-5", "openai", 160, 2}}, details.ModelSeries[0].Models)
	assert.EqualValues(t, 4320, details.Performance.WindowMinutes)
	assert.EqualValues(t, 1, details.Performance.TTFTSamples)
	assert.InDelta(t, 400, *details.Performance.TTFTMs, 1e-10)
	assert.EqualValues(t, 1, details.Performance.TPOTSamples)
	assert.InDelta(t, 1600.0/9, *details.Performance.TPOTMs, 1e-10)
	assert.InDelta(t, 40.0/4320, *details.Performance.TPM, 1e-10)
	assert.InDelta(t, 1.0/4320, *details.Performance.RPM, 1e-10)
	assert.Equal(t, users[0].Id, details.MonthlyMembers[0].Members[0].ID)

	require.NoError(t, db.Model(&users[0]).Update("department", "Product").Error)
	filter.Departments = []string{"Product"}
	transferred, err := getDepartmentOverview(ctx, filter, now)
	require.NoError(t, err)
	assert.EqualValues(t, 160, transferred.Summary.TotalTokens)
	assert.EqualValues(t, 1, transferred.Summary.TotalMembers)
	assert.InDelta(t, 160.0/3, *transferred.Summary.DailyPerCapitaTokens, 1e-10)
	assert.Equal(t, overview.UserGrowth, transferred.UserGrowth)
	assert.Len(t, transferred.MemberDistribution, 3)
	filter.Departments = []string{"Unknown"}
	empty, err := getDepartmentOverview(ctx, filter, now)
	require.NoError(t, err)
	assert.Nil(t, empty.Summary.DailyPerCapitaTokens)
	assert.Nil(t, empty.Summary.OutputTokenRatio)
	assert.Nil(t, empty.Summary.CacheHitRate)
	assert.Equal(t, transferred.MemberDistribution, empty.MemberDistribution)
	assert.Equal(t, overview.UserGrowth, empty.UserGrowth)
	future, err := getDepartmentOverview(ctx, InsightsFilter{From: "2026-08-03", To: "2026-08-09", Granularity: "week"}, now)
	require.NoError(t, err)
	assert.Empty(t, future.Series)
	assert.Zero(t, future.Summary.NaturalDays)
	assert.Nil(t, future.Summary.DailyAvgTokens)

	// The second run recomputes the last two days. Retention of older
	// live rollups and archive rows is independent of log pruning.
	require.NoError(t, logDB.Delete(&logs[0]).Error)
	require.NoError(t, logDB.Delete(&logs[2]).Error)
	more := make([]model.Log, 2001)
	for i := range more {
		more[i] = model.Log{UserId: users[1].Id, CreatedAt: august.Unix(), ModelName: "claude-sonnet", Type: model.LogTypeConsume, IsStream: true,
			PromptTokens: 3, CompletionTokens: 2, UseTime: 1, Other: `{"frt":1000}`}
	}
	require.NoError(t, logDB.CreateInBatches(more, 40).Error)
	stale := model.InsightsUserModelDaily{StatDate: "2026-08-02", UserId: users[1].Id, ModelName: "gpt-stale", Source: model.InsightsSourceNewAPI, UpdatedAt: now.Unix()}
	require.NoError(t, db.Create(&stale).Error)
	require.NoError(t, rollupInsights(ctx, now.Add(time.Minute)))
	require.NoError(t, rollupInsights(ctx, now.Add(2*time.Minute)))
	var updated model.InsightsUserModelDaily
	require.NoError(t, db.Take(&updated, second.Id).Error)
	assert.EqualValues(t, 2002, updated.UsageCount)
	assert.EqualValues(t, 2002, updated.FirstTokenSamples)
	assert.EqualValues(t, 1, updated.TpotSamples)
	assert.Zero(t, updated.FailureCount)
	require.ErrorIs(t, db.Take(&model.InsightsUserModelDaily{}, stale.Id).Error, gorm.ErrRecordNotFound)
	var persisted model.InsightsUserModelDaily
	require.NoError(t, db.Take(&persisted, first.Id).Error)
	assert.Equal(t, first, persisted)
	persisted = model.InsightsUserModelDaily{}
	require.NoError(t, db.Take(&persisted, archive.Id).Error)
	assert.Equal(t, archive, persisted)

	t.Run("retention boundary keeps existing totals and models", func(t *testing.T) {
		cutoff := august.Add(time.Hour)
		require.NoError(t, logDB.Create(&[]model.Log{
			{UserId: users[0].Id, CreatedAt: august.Unix(), ModelName: "gpt-partial", Type: model.LogTypeConsume, PromptTokens: 20},
			{UserId: users[0].Id, CreatedAt: cutoff.Unix(), ModelName: "gpt-partial", Type: model.LogTypeConsume, PromptTokens: 30},
		}).Error)
		require.NoError(t, rollupInsights(ctx, now.Add(3*time.Minute)))
		query := db.Where("source = ? AND stat_date = ?", model.InsightsSourceNewAPI, "2026-08-01").Order("model_name")
		var before []model.InsightsUserModelDaily
		require.NoError(t, query.Find(&before).Error)
		require.Len(t, before, 2)
		assert.EqualValues(t, 50, before[1].InputTokens)

		require.NoError(t, logDB.Where("created_at < ?", cutoff.Unix()).Delete(&model.Log{}).Error)
		require.NoError(t, rollupInsights(ctx, now.Add(4*time.Minute)))
		var after []model.InsightsUserModelDaily
		require.NoError(t, query.Find(&after).Error)
		assert.Equal(t, before, after)
	})

	t.Run("catch up missed days and preserve model identifiers", func(t *testing.T) {
		// The last captured day is Aug 1. Aug 4 and Aug 5 are both
		// older than yesterday when rollup resumes on Aug 8.
		day := august.AddDate(0, 0, 3)
		longModel := strings.Repeat("a", 140) + strings.Repeat("界", 38) + "z"
		require.Len(t, longModel, 255)
		later := []model.Log{
			{UserId: users[0].Id, CreatedAt: day.Unix(), ModelName: longModel, Type: model.LogTypeConsume, PromptTokens: 10},
			{UserId: users[0].Id, CreatedAt: day.AddDate(0, 0, 1).Unix(), ModelName: "gpt-missed", Type: model.LogTypeConsume, PromptTokens: 20},
			{UserId: users[0].Id, CreatedAt: day.AddDate(0, 0, 1).Add(time.Hour).Unix(), ModelName: "gpt-missed", Type: model.LogTypeConsume, PromptTokens: 30},
			{UserId: users[0].Id, CreatedAt: day.AddDate(0, 0, 1).Unix(), ModelName: longModel[:254] + "界", Type: model.LogTypeConsume},
		}
		require.NoError(t, logDB.Create(&later).Error)

		// A write on the primary connection must succeed even while
		// the rollup is querying its separately configured log database.
		const callback = "test:insights_write_during_log_scan"
		var wroteDuringScan bool
		require.NoError(t, logDB.Callback().Query().Before("gorm:query").Register(callback, func(query *gorm.DB) {
			if wroteDuringScan || query.Statement.Table != "logs" {
				return
			}
			wroteDuringScan = true
			writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if err := db.WithContext(writeCtx).Model(&archive).UpdateColumn("updated_at", archive.UpdatedAt).Error; err != nil {
				_ = query.AddError(err)
			}
		}))
		t.Cleanup(func() { assert.NoError(t, logDB.Callback().Query().Remove(callback)) })
		require.NoError(t, rollupInsights(ctx, day.AddDate(0, 0, 4)))
		require.True(t, wroteDuringScan)

		var rows []model.InsightsUserModelDaily
		require.NoError(t, db.Where("source = ? AND stat_date IN ?", model.InsightsSourceNewAPI, []string{"2026-08-04", "2026-08-05"}).Order("stat_date, model_name").Find(&rows).Error)
		require.Len(t, rows, 3)
		assert.Equal(t, longModel, rows[0].ModelName)
		assert.Equal(t, longModel[:254], rows[1].ModelName)
		assert.EqualValues(t, 50, rows[2].InputTokens)
	})
}

func TestInsightsPromptTokenAccounting(t *testing.T) {
	for _, tc := range []struct {
		name, metadata     string
		prompt             int
		input, read, write int64
	}{
		{"inclusive cache prefix overlap", `{"cache_tokens":7,"cache_creation_tokens":6}`, 10, 0, 7, 3},
		{"legacy Claude", `{"claude":true,"cache_tokens":7,"cache_creation_tokens":6}`, 10, 10, 7, 6},
		{"legacy Claude-derived cache split", `{"cache_tokens":7,"cache_creation_tokens_5m":4,"cache_creation_tokens_1h":2}`, 10, 10, 7, 6},
		{"normalized total precedes logged prompt", `{"input_tokens_total":25,"usage_semantic":"anthropic","cache_tokens":7,"cache_creation_tokens":6}`, 10, 12, 7, 6},
		{"malformed metadata", `{"cache_tokens":7,`, 10, 10, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var row model.InsightsUserModelDaily
			addInsightsLog(&row, model.Log{Type: model.LogTypeConsume, PromptTokens: tc.prompt, Other: tc.metadata, IsStream: true})
			assert.Equal(t, tc.input, row.InputTokens)
			assert.Equal(t, tc.read, row.CacheReadTokens)
			assert.Equal(t, tc.write, row.CacheCreationTokens)
			assert.Zero(t, row.FirstTokenSamples)
			assert.Zero(t, row.TpotSamples)
		})
	}
}
