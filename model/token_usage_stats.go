package model

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// TokenUsageTotals contains the integer quantities recorded in consume logs.
type TokenUsageTotals struct {
	Requests     int64
	InputTokens  int64
	OutputTokens int64
	GrossQuota   int64
	NetQuota     int64
}

type DailyTokenUsage struct {
	TokenUsageTotals
	Day int
}

type ModelTokenUsage struct {
	TokenUsageTotals
	ModelName string
}

// TokenUsageStats returns the log statistics or the first failed aggregate query.
func TokenUsageStats(ctx context.Context, token *Token, firstDay, now, start, end time.Time, days int) (total TokenUsageTotals, daily []DailyTokenUsage, models []ModelTokenUsage, err error) {
	// Positive settlements are consume rows with pre_consumed_quota metadata.
	// Empty metadata is common on historical consume rows.
	settlement := "JSON_EXTRACT(NULLIF(other, ''), '$.pre_consumed_quota') IS NOT NULL"
	switch {
	case common.UsingLogDatabase(common.DatabaseTypePostgreSQL):
		settlement = "(CAST(NULLIF(other, '') AS jsonb) -> 'pre_consumed_quota') IS NOT NULL"
	case common.UsingLogDatabase(common.DatabaseTypeClickHouse):
		settlement = "JSONHas(other, 'pre_consumed_quota')"
	}
	sums := fmt.Sprintf(`COUNT(CASE WHEN type = %[1]d AND NOT (%[2]s) THEN 1 END) AS requests,
		COALESCE(SUM(prompt_tokens), 0) AS input_tokens, COALESCE(SUM(completion_tokens), 0) AS output_tokens,
		COALESCE(SUM(CASE WHEN type = %[1]d THEN quota ELSE 0 END), 0) AS gross_quota,
		COALESCE(SUM(CASE WHEN type = %[1]d THEN quota ELSE -quota END), 0) AS net_quota`, LogTypeConsume, settlement)

	scoped := LOG_DB.WithContext(ctx).Model(&Log{}).
		Where("token_id = ? AND user_id = ? AND type IN ?", token.Id, token.UserId, []int{LogTypeConsume, LogTypeRefund}).
		Session(&gorm.Session{})
	if err = scoped.Select(sums).Scan(&total).Error; err != nil {
		return
	}
	// Calendar midnights in the requested location can be 23 or 25 hours apart.
	// Aggregate on the log database and return at most one row per day.
	var bucket strings.Builder
	var boundaries []any
	bucket.WriteString("CASE")
	for i := 1; i < days; i++ {
		fmt.Fprintf(&bucket, " WHEN created_at < ? THEN %d", i-1)
		boundaries = append(boundaries, firstDay.AddDate(0, 0, i).Unix())
	}
	dayExpr := "0"
	if days > 1 {
		fmt.Fprintf(&bucket, " ELSE %d END", days-1)
		dayExpr = bucket.String()
	}
	if err = scoped.Where("created_at >= ? AND created_at <= ?", firstDay.Unix(), now.Unix()).
		Select(dayExpr+" AS day, "+sums, boundaries...).
		Group("day").Order("day").Scan(&daily).Error; err != nil {
		return
	}
	err = scoped.Where("created_at >= ? AND created_at < ?", start.Unix(), end.Unix()).
		Select("model_name, " + sums).
		Group("model_name").Order("model_name").Scan(&models).Error
	return
}
