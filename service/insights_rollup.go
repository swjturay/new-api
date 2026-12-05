package service

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	insightsTimezone        = "Asia/Shanghai"
	insightsDayWriteTimeout = 30 * time.Second
)

// All Insights dates, including the historical archive, use UTC+8.
var insightsLocation = time.FixedZone(insightsTimezone, 8*60*60)

var insightsRollupMu sync.Mutex

func RunInsightsRollupSchedule() {
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for range timer.C {
		if err := RollupInsights(context.Background()); err != nil {
			common.SysError(common.LogText("Insights rollup failed: %s", err.Error()))
		}
		timer.Reset(5 * time.Minute)
	}
}

func RollupInsights(ctx context.Context) error {
	insightsRollupMu.Lock()
	defer insightsRollupMu.Unlock()
	return rollupInsights(ctx, time.Now())
}

func rollupInsights(ctx context.Context, now time.Time) error {
	today, updatedAt := insightsDay(now), now.Unix()
	db, logDB := model.DB.WithContext(ctx), model.LOG_DB.WithContext(ctx)
	earliest, err := earliestInsightsLog(logDB)
	if err != nil || !earliest.Valid {
		return err
	}

	var latest []string
	if err := db.Model(&model.InsightsUserModelDaily{}).Where("source = ?", model.InsightsSourceNewAPI).
		Order("stat_date DESC").Limit(1).Pluck("stat_date", &latest).Error; err != nil {
		return err
	}
	start := insightsDay(time.Unix(earliest.Int64, 0))
	if len(latest) > 0 {
		latestDay, err := time.ParseInLocation(time.DateOnly, latest[0], insightsLocation)
		if err != nil {
			return fmt.Errorf("parse latest Insights rollup date: %w", err)
		}
		if previousDay := latestDay.AddDate(0, 0, -1); previousDay.After(start) {
			start = previousDay
		}
	}

	for day := start; !day.After(today); day = day.AddDate(0, 0, 1) {
		daily, err := aggregateInsightsDay(logDB, day, updatedAt)
		if err != nil {
			return fmt.Errorf("scan Insights logs for %s: %w", day.Format(time.DateOnly), err)
		}
		retentionBoundary := false
		if day.Before(today) {
			retentionBoundary = earliest.Int64 > day.Unix()
			// Retention can advance during a scan. Check again before
			// treating the in-memory totals as a full day.
			earliest, err = earliestInsightsLog(logDB)
			if err != nil || !earliest.Valid {
				return err
			}
			retentionBoundary = retentionBoundary || earliest.Int64 > day.Unix()
		}
		writeCtx, cancel := context.WithTimeout(ctx, insightsDayWriteTimeout)
		err = replaceInsightsDay(db.WithContext(writeCtx), day.Format(time.DateOnly), daily, updatedAt, retentionBoundary)
		cancel()
		if err != nil {
			return fmt.Errorf("roll up %s: %w", day.Format(time.DateOnly), err)
		}
	}
	return rollupInsightsCosts(ctx, db, logDB, now)
}

func earliestInsightsLog(logDB *gorm.DB) (sql.NullInt64, error) {
	var earliest sql.NullInt64
	expression := "MIN(created_at)"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse's MIN returns zero on empty non-nullable input.
		expression = "minOrNull(created_at)"
	}
	err := logDB.Model(&model.Log{}).Select(expression).
		Where("type IN ?", []int{model.LogTypeConsume, model.LogTypeError}).Row().Scan(&earliest)
	return earliest, err
}

type insightsRollupKey struct {
	userID    int
	modelName string
}

func aggregateInsightsDay(logDB *gorm.DB, day time.Time, updatedAt int64) (map[insightsRollupKey]*model.InsightsUserModelDaily, error) {
	date := day.Format(time.DateOnly)
	logs := logDB.Model(&model.Log{}).
		Select("id", "user_id", "model_name", "type", "prompt_tokens", "completion_tokens", "quota", "use_time", "is_stream", "other").
		Where("created_at >= ? AND created_at < ? AND type IN ?", day.Unix(), day.AddDate(0, 0, 1).Unix(), []int{model.LogTypeConsume, model.LogTypeError})
	daily := make(map[insightsRollupKey]*model.InsightsUserModelDaily)
	if err := visitInsightsLogs(logs, func(log model.Log) {
		modelName := log.ModelName
		if len(modelName) > model.InsightsModelNameMaxBytes {
			end := model.InsightsModelNameMaxBytes
			for end > 0 && !utf8.RuneStart(modelName[end]) {
				end--
			}
			modelName = modelName[:end]
		}
		key := insightsRollupKey{log.UserId, modelName}
		row := daily[key]
		if row == nil {
			row = &model.InsightsUserModelDaily{
				StatDate: date, UserId: key.userID, ModelName: key.modelName, Platform: insightsPlatform(key.modelName),
				Source: model.InsightsSourceNewAPI, UpdatedAt: updatedAt,
			}
			daily[key] = row
		}
		addInsightsLog(row, log)
	}); err != nil {
		return nil, err
	}
	return daily, nil
}

func replaceInsightsDay(db *gorm.DB, date string, daily map[insightsRollupKey]*model.InsightsUserModelDaily, updatedAt int64, retentionBoundary bool) error {
	rows := make([]*model.InsightsUserModelDaily, 0, len(daily))
	for _, row := range daily {
		rows = append(rows, row)
	}
	return writeInsightsRollup(db, func(tx *gorm.DB) error {
		var existing []model.InsightsUserModelDaily
		window := tx.Where("source = ? AND stat_date = ?", model.InsightsSourceNewAPI, date)
		if err := window.Session(&gorm.Session{}).Select("id", "user_id", "model_name", "updated_at").Find(&existing).Error; err != nil {
			return err
		}
		if retentionBoundary && len(existing) > 0 {
			return nil
		}
		staleIDs := make([]uint, 0)
		for _, row := range existing {
			// A newer scan (or another scan in the same second) already committed.
			if row.UpdatedAt >= updatedAt {
				return nil
			}
			if daily[insightsRollupKey{row.UserId, row.ModelName}] == nil {
				staleIDs = append(staleIDs, row.Id)
			}
		}
		for ids := range slices.Chunk(staleIDs, 500) {
			if err := window.Session(&gorm.Session{}).Where("id IN ?", ids).Delete(&model.InsightsUserModelDaily{}).Error; err != nil {
				return err
			}
		}

		if len(rows) > 0 {
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "stat_date"}, {Name: "user_id"}, {Name: "model_name"}, {Name: "source"}},
				DoUpdates: clause.AssignmentColumns([]string{
					"platform", "usage_count", "success_count", "failure_count", "input_tokens", "output_tokens",
					"cache_creation_tokens", "cache_read_tokens", "quota_used", "duration_sum_ms", "duration_samples",
					"first_token_sum_ms", "first_token_samples", "tpot_sum_ms", "tpot_samples", "updated_at",
				}),
			}).CreateInBatches(rows, 40).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func writeInsightsRollup(db *gorm.DB, write func(*gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Separate nodes can scan concurrently. Serialize only the writes.
		lock := model.SystemTaskLock{Type: "insights_rollup"}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "type"}}, DoUpdates: clause.AssignmentColumns([]string{"updated_at"}),
		}).Create(&lock).Error; err != nil {
			return err
		}
		if err := write(tx); err != nil {
			return err
		}
		return tx.Delete(&lock).Error
	})
}

func rollupInsightsCosts(ctx context.Context, db, logDB *gorm.DB, now time.Time) error {
	earliest, err := earliestInsightsLog(logDB)
	if err != nil || !earliest.Valid {
		return err
	}
	today := insightsDay(now)
	first, _ := time.ParseInLocation(insightsCostMonthLayout, insightsCostFirstMonth, insightsLocation)
	start := insightsDay(time.Unix(earliest.Int64, 0))
	if start.Before(first) {
		start = first
	}
	var months []string
	if err := db.Model(&model.InsightsCostMonthlyUserUsage{}).Where("source = ?", model.InsightsSourceNewAPI).
		Order("month DESC").Limit(1).Pluck("month", &months).Error; err != nil {
		return err
	}
	if len(months) > 0 {
		latest, err := time.ParseInLocation(insightsCostMonthLayout, months[0], insightsLocation)
		if err != nil {
			return fmt.Errorf("parse latest cost rollup month: %w", err)
		}
		if previous := latest.AddDate(0, -1, 0); previous.After(start) {
			start = previous
		}
	}
	var snapshots []struct {
		Month     string
		UpdatedAt int64
	}
	if err := db.Model(&model.InsightsCostMonthlyUserUsage{}).
		Where("source = ? AND month BETWEEN ? AND ?", model.InsightsCostSourceNewAPIMonthly, start.Format(insightsCostMonthLayout), today.Format(insightsCostMonthLayout)).
		Select("month, MAX(updated_at) AS updated_at").Group("month").Scan(&snapshots).Error; err != nil {
		return err
	}
	coveredThrough := make(map[string]int64, len(snapshots))
	for _, snapshot := range snapshots {
		coveredThrough[snapshot.Month] = snapshot.UpdatedAt
	}
	for day := start; !day.After(today); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		from := day.Unix()
		if covered := coveredThrough[day.Format(insightsCostMonthLayout)]; covered >= from {
			if covered >= day.AddDate(0, 0, 1).Unix()-1 || covered >= now.Unix() {
				continue
			}
			from = covered + 1
		}
		rows, err := aggregateInsightsCostDay(logDB, day, from, now)
		if err != nil {
			return fmt.Errorf("scan Insights cost logs for %s: %w", date, err)
		}
		retentionBoundary := false
		if day.Before(today) {
			retentionBoundary = earliest.Int64 > day.Unix()
			earliest, err = earliestInsightsLog(logDB)
			if err != nil || !earliest.Valid {
				return err
			}
			retentionBoundary = retentionBoundary || earliest.Int64 > day.Unix()
		}
		writeCtx, cancel := context.WithTimeout(ctx, insightsDayWriteTimeout)
		err = writeInsightsRollup(db.WithContext(writeCtx), func(tx *gorm.DB) error {
			window := tx.Where("source = ? AND stat_date = ?", model.InsightsSourceNewAPI, date)
			var newest []int64
			if err := window.Session(&gorm.Session{}).Model(&model.InsightsCostMonthlyUserUsage{}).
				Order("updated_at DESC").Limit(1).Pluck("updated_at", &newest).Error; err != nil {
				return err
			}
			if len(newest) > 0 && (retentionBoundary || newest[0] >= now.Unix()) {
				return nil
			}
			if err := window.Delete(&model.InsightsCostMonthlyUserUsage{}).Error; err != nil {
				return err
			}
			if len(rows) == 0 {
				return nil
			}
			return tx.CreateInBatches(rows, 100).Error
		})
		cancel()
		if err != nil {
			return fmt.Errorf("roll up Insights costs for %s: %w", date, err)
		}
	}
	return nil
}

func aggregateInsightsCostDay(logDB *gorm.DB, day time.Time, from int64, now time.Time) ([]model.InsightsCostMonthlyUserUsage, error) {
	type usageKey struct{ channelID, userID int }
	usage := make(map[usageKey]*model.InsightsUserModelDaily)
	logs := logDB.Model(&model.Log{}).
		Select("id", "user_id", "channel_id", "type", "prompt_tokens", "completion_tokens", "quota", "other").
		Where("created_at >= ? AND created_at < ? AND created_at <= ? AND type = ? AND channel_id > 0",
			from, day.AddDate(0, 0, 1).Unix(), now.Unix(), model.LogTypeConsume)
	if err := visitInsightsLogs(logs, func(log model.Log) {
		key := usageKey{log.ChannelId, log.UserId}
		if usage[key] == nil {
			usage[key] = &model.InsightsUserModelDaily{}
		}
		addInsightsLog(usage[key], log)
	}); err != nil {
		return nil, err
	}
	rows := make([]model.InsightsCostMonthlyUserUsage, 0, len(usage))
	for key, total := range usage {
		micros := math.Round(float64(total.QuotaUsed) / common.QuotaPerUnit * 1_000_000)
		if math.IsNaN(micros) || micros >= 1<<63 || micros < -1<<63 {
			return nil, fmt.Errorf("platform cost is out of range for channel %d, user %d", key.channelID, key.userID)
		}
		rows = append(rows, model.InsightsCostMonthlyUserUsage{
			StatDate: day.Format(time.DateOnly), Month: day.Format(insightsCostMonthLayout), AccountKey: model.InsightsChannelAccountKey(key.channelID),
			UserId: key.userID, Source: model.InsightsSourceNewAPI, RequestCount: total.UsageCount,
			Tokens:             total.InputTokens + total.CacheReadTokens + total.CacheCreationTokens + total.OutputTokens,
			PlatformCostMicros: int64(micros), UpdatedAt: now.Unix(),
		})
	}
	return rows, nil
}

func visitInsightsLogs(logs *gorm.DB, visit func(model.Log)) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse logs can share id=0. Stream its result blocks instead
		// of assuming a unique cursor or dropping rows with duplicate IDs.
		rows, err := logs.Rows()
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var log model.Log
			if err := logs.ScanRows(rows, &log); err != nil {
				return err
			}
			visit(log)
		}
		return rows.Err()
	}

	const pageSize = 2000
	var lastID int
	page := make([]model.Log, 0, pageSize)
	for {
		if err := logs.Session(&gorm.Session{}).Where("id > ?", lastID).Order("id").Limit(pageSize).Find(&page).Error; err != nil {
			return err
		}
		for _, log := range page {
			visit(log)
		}
		if len(page) < pageSize {
			return nil
		}
		lastID = page[len(page)-1].Id
		page = page[:0]
	}
}

func addInsightsLog(row *model.InsightsUserModelDaily, log model.Log) {
	if log.Type == model.LogTypeError {
		row.FailureCount++
		return
	}
	row.UsageCount++
	row.SuccessCount++
	row.QuotaUsed += int64(log.Quota)

	var other struct {
		CacheRead       int64    `json:"cache_tokens"`
		CacheCreation   int64    `json:"cache_creation_tokens"`
		CacheCreation5m int64    `json:"cache_creation_tokens_5m"`
		CacheCreation1h int64    `json:"cache_creation_tokens_1h"`
		CacheWrite      *int64   `json:"cache_write_tokens"`
		FirstTokenMs    *float64 `json:"frt"`
		InputTotal      int64    `json:"input_tokens_total"`
		UsageSemantic   string   `json:"usage_semantic"`
		Claude          bool     `json:"claude"`
	}
	// Legacy rows can have empty or malformed metadata. Retain their counts and prompt/output.
	parsed := other
	if log.Other != "" && common.UnmarshalJsonStr(log.Other, &parsed) == nil {
		other = parsed
	}

	read := max(other.CacheRead, 0)
	write := max(other.CacheCreation, max(other.CacheCreation5m, 0)+max(other.CacheCreation1h, 0))
	if other.CacheWrite != nil {
		write = max(*other.CacheWrite, 0)
	}
	input := int64(max(log.PromptTokens, 0))
	// Anthropic logs (including OpenRouter's adjusted counts) and legacy
	// Claude-derived rows with split writes already exclude cache tokens.
	exclusive := other.UsageSemantic == "anthropic" || other.Claude ||
		(other.UsageSemantic == "" && other.InputTotal == 0 && (other.CacheCreation5m > 0 || other.CacheCreation1h > 0))
	if other.InputTotal > 0 || !exclusive {
		if other.InputTotal > 0 {
			input = other.InputTotal
		}
		// Some providers report overlapping cache prefix counts. Allocate
		// reads first and cap writes to the remaining inclusive input total.
		read = min(read, input)
		write = min(write, input-read)
		input -= read + write
	}
	output := int64(max(log.CompletionTokens, 0))
	row.InputTokens += input
	row.OutputTokens += output
	row.CacheReadTokens += read
	row.CacheCreationTokens += write

	duration := int64(log.UseTime) * 1000
	if log.UseTime >= 0 {
		row.DurationSumMs += duration
		row.DurationSamples++
	}
	if log.IsStream && other.FirstTokenMs != nil && *other.FirstTokenMs >= 0 {
		frt := *other.FirstTokenMs
		row.FirstTokenSumMs += int64(frt)
		row.FirstTokenSamples++
		if output > 1 && float64(duration) > frt {
			row.TpotSumMs += (float64(duration) - frt) / float64(output-1)
			row.TpotSamples++
		}
	}
}

func insightsPlatform(modelName string) string {
	name := strings.ToLower(strings.TrimSpace(modelName))
	switch {
	case strings.HasPrefix(name, "claude"):
		return "anthropic"
	case strings.HasPrefix(name, "gemini"):
		return "gemini"
	case strings.HasPrefix(name, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(name, "glm"):
		return "zhipu"
	case strings.HasPrefix(name, "grok"):
		return "xai"
	case strings.HasPrefix(name, "qwen"):
		return "qwen"
	case strings.HasPrefix(name, "minimax"):
		return "minimax"
	case strings.HasPrefix(name, "kimi"), strings.HasPrefix(name, "moonshot"):
		return "kimi"
	case strings.HasPrefix(name, "gpt"), strings.HasPrefix(name, "o1"), strings.HasPrefix(name, "o3"), strings.HasPrefix(name, "o4"), strings.HasPrefix(name, "codex"):
		return "openai"
	default:
		return "unknown"
	}
}
