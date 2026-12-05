package model

const (
	InsightsSourceNewAPI  = "newapi"
	InsightsSourceSub2API = "sub2api"
)

const InsightsModelNameMaxBytes = 255

type InsightsUserModelDaily struct {
	Id                  uint   `gorm:"primaryKey"`
	StatDate            string `gorm:"type:varchar(10);not null;index:idx_insights_umd_source_date,priority:2;uniqueIndex:idx_insights_umd_key,priority:1"`
	UserId              int    `gorm:"not null;index;uniqueIndex:idx_insights_umd_key,priority:2"`
	ModelName           string `gorm:"type:varchar(255);not null;index;uniqueIndex:idx_insights_umd_key,priority:3"`
	Platform            string `gorm:"type:varchar(32);not null;default:''"`
	Source              string `gorm:"type:varchar(16);not null;default:'newapi';index:idx_insights_umd_source_date,priority:1;uniqueIndex:idx_insights_umd_key,priority:4"`
	UsageCount          int64
	SuccessCount        int64
	FailureCount        int64
	InputTokens         int64
	OutputTokens        int64
	CacheCreationTokens int64
	CacheReadTokens     int64
	QuotaUsed           int64
	DurationSumMs       int64
	DurationSamples     int64
	FirstTokenSumMs     int64
	FirstTokenSamples   int64
	TpotSumMs           float64
	TpotSamples         int64
	UpdatedAt           int64
}

func (InsightsUserModelDaily) TableName() string {
	return "insights_user_model_daily"
}
