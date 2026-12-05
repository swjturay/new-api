package model

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type InsightsCostAccount struct {
	Id           uint   `gorm:"primaryKey"`
	AccountKey   string `gorm:"type:varchar(64);not null;uniqueIndex:idx_insights_cost_acct_key"`
	ChannelId    *int   `gorm:"index:idx_insights_cost_acct_ch"`
	Name         string `gorm:"type:varchar(128)"`
	Platform     string `gorm:"type:varchar(32)"`
	AuthType     string `gorm:"type:varchar(32)"`
	Status       string `gorm:"type:varchar(32)"`
	IsArchived   bool   `gorm:"not null;default:false"`
	DeletedMonth string `gorm:"type:varchar(7);default:''"`
	UpdatedAt    int64
}

type InsightsCostAccountMonth struct {
	Id                uint   `gorm:"primaryKey"`
	AccountKey        string `gorm:"type:varchar(64);not null;uniqueIndex:idx_insights_cost_am_key,priority:1"`
	Month             string `gorm:"type:varchar(7);not null;uniqueIndex:idx_insights_cost_am_key,priority:2;index:idx_insights_cost_am_month"`
	Registered        bool   `gorm:"not null"`
	ContributorUserId *int   `gorm:"index"`
	PaymentMethod     string `gorm:"type:varchar(32);default:''"`
	ActualCostCents   *int64
	Notes             string `gorm:"type:text"`
	UpdatedBy         *int
	CreatedAt         int64
	UpdatedAt         int64
}

const InsightsCostSourceNewAPIMonthly = "newapi-monthly"

type InsightsCostMonthlyUserUsage struct {
	Id                 uint   `gorm:"primaryKey"`
	StatDate           string `gorm:"type:varchar(10);not null;default:'';uniqueIndex:idx_insights_cmu_day_key,priority:1;index:idx_insights_cmu_source_date,priority:2"`
	Month              string `gorm:"type:varchar(7);not null;index:idx_insights_cmu_source_month,priority:2"`
	AccountKey         string `gorm:"type:varchar(64);not null;uniqueIndex:idx_insights_cmu_day_key,priority:2"`
	UserId             int    `gorm:"not null;uniqueIndex:idx_insights_cmu_day_key,priority:3"`
	Source             string `gorm:"type:varchar(16);not null;default:'newapi';uniqueIndex:idx_insights_cmu_day_key,priority:4;index:idx_insights_cmu_source_month,priority:1;index:idx_insights_cmu_source_date,priority:1"`
	RequestCount       int64
	Tokens             int64
	PlatformCostMicros int64
	UpdatedAt          int64
}

func (InsightsCostMonthlyUserUsage) TableName() string {
	return "insights_cost_monthly_user_usage"
}

func MigrateInsightsCostUsage(db *gorm.DB) error {
	usage := &InsightsCostMonthlyUserUsage{}
	migrator := db.Migrator()
	const monthlyIndex = "idx_insights_cmu_key"
	if migrator.HasTable(usage) && !migrator.HasColumn(usage, "StatDate") {
		if err := migrator.AddColumn(usage, "StatDate"); err != nil {
			return err
		}
	}
	if migrator.HasIndex(usage, monthlyIndex) {
		if err := db.Transaction(func(tx *gorm.DB) error {
			// The previous index guarantees one row per month, account, user, and source.
			firstOfMonth := gorm.Expr("CONCAT(month, '-01')")
			if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
				firstOfMonth = gorm.Expr("month || '-01'")
			}
			if err := tx.Model(usage).Where("source = ? AND stat_date = ''", InsightsSourceSub2API).
				UpdateColumn("stat_date", firstOfMonth).Error; err != nil {
				return err
			}
			// Preserve pre-release New API snapshots even if their raw logs were pruned.
			// Their update time is the inclusive log cutoff used when they were built.
			return tx.Model(usage).Where("source = ? AND stat_date = ''", InsightsSourceNewAPI).
				UpdateColumns(map[string]any{"stat_date": firstOfMonth, "source": InsightsCostSourceNewAPIMonthly}).Error
		}); err != nil {
			return err
		}
	}
	if err := db.AutoMigrate(usage); err != nil {
		return err
	}
	if migrator.HasIndex(usage, monthlyIndex) {
		return migrator.DropIndex(usage, monthlyIndex)
	}
	return nil
}

var (
	ErrCostAccountNotFound     = errors.New("cost account not found")
	ErrCostContributorNotFound = errors.New("cost contributor not found")
	ErrCostDeletedAccount      = errors.New("cost account is deleted for the selected month")
	ErrCostStopConflict        = errors.New("cost stop conflicts with confirmed actual cost")
)

func InsightsChannelAccountKey(channelID int) string {
	return "channel:" + strconv.Itoa(channelID)
}

// InsightsCostChannels projects only the fields needed for cost reporting.
func InsightsCostChannels(db *gorm.DB) *gorm.DB {
	return db.Model(&Channel{}).Select("id", "name", "type", "status", "other_info")
}

func InsightsCostAccountForChannel(ch Channel, hasCPRTelemetry bool) InsightsCostAccount {
	platform := strings.ToLower(constant.ChannelTypeNames[ch.Type])
	authType := "apikey"
	switch ch.Type {
	case constant.ChannelTypeOpenAI, constant.ChannelTypeOpenAIMax, constant.ChannelTypeCodex:
		platform = "openai"
	case constant.ChannelTypeGemini, constant.ChannelTypeVertexAi, constant.ChannelTypePaLM:
		platform = "gemini"
	case constant.ChannelTypeZhipu_v4:
		platform = "zhipu"
	}
	if platform == "" {
		platform = "unknown"
	}
	if ch.Type == constant.ChannelTypeCodex {
		authType = "oauth"
	}
	if hasCPRTelemetry {
		authType = "cpr"
	}
	status := "disabled"
	if ch.Status == common.ChannelStatusEnabled {
		status = "active"
	}
	return InsightsCostAccount{
		AccountKey: InsightsChannelAccountKey(ch.Id), ChannelId: &ch.Id, Name: ch.Name,
		Platform: platform, AuthType: authType, Status: status,
	}
}

// WriteInsightsCostMonth serializes saves, stops and live channel deletion.
func WriteInsightsCostMonth(ctx context.Context, effectiveMonth string, row *InsightsCostAccountMonth) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var writerLock *SystemTaskLock
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			// Acquire SQLite's writer lock before reading to avoid a deferred
			// transaction trying to upgrade an outdated read snapshot.
			writerLock = &SystemTaskLock{Type: "insights_cost_write"}
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(writerLock).Error; err != nil {
				return err
			}
		}
		var ch Channel
		if suffix, live := strings.CutPrefix(row.AccountKey, "channel:"); live {
			id, err := strconv.Atoi(suffix)
			if err != nil || id <= 0 || row.AccountKey != InsightsChannelAccountKey(id) {
				return ErrCostAccountNotFound
			}
			err = InsightsCostChannels(lockForUpdate(tx)).Where("id = ?", id).Take(&ch).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		var account InsightsCostAccount
		err := lockForUpdate(tx).Where("account_key = ?", row.AccountKey).Take(&account).Error
		if errors.Is(err, gorm.ErrRecordNotFound) && ch.Id > 0 {
			account = InsightsCostAccountForChannel(ch, ch.GetCPRTelemetry() != nil)
			name := []rune(account.Name)
			account.Name = string(name[:min(len(name), 128)])
			err = tx.Create(&account).Error
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCostAccountNotFound
		}
		if err != nil {
			return err
		}
		if account.DeletedMonth != "" && effectiveMonth > account.DeletedMonth {
			return ErrCostDeletedAccount
		}
		if row.Registered {
			var contributor User
			if err := tx.Select("id").Take(&contributor, "id = ?", row.ContributorUserId).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrCostContributorNotFound
				}
				return err
			}
		} else {
			var count int64
			if err := tx.Model(row).Where("account_key = ? AND month >= ? AND actual_cost_cents IS NOT NULL", row.AccountKey, row.Month).
				Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return ErrCostStopConflict
			}
			if err := tx.Where("account_key = ? AND month > ? AND actual_cost_cents IS NULL", row.AccountKey, row.Month).
				Delete(&InsightsCostAccountMonth{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "account_key"}, {Name: "month"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"registered", "contributor_user_id", "payment_method", "actual_cost_cents", "notes", "updated_by", "updated_at",
			}),
		}).Create(row).Error; err != nil {
			return err
		}
		if writerLock != nil {
			return tx.Delete(writerLock).Error
		}
		return nil
	})
}

func archiveChannelCostAccounts(tx *gorm.DB, ids []int) error {
	if len(ids) == 0 || !tx.Migrator().HasTable(&InsightsCostAccount{}) {
		return nil
	}
	var channels []Channel
	if err := InsightsCostChannels(lockForUpdate(tx)).Where("id IN ?", ids).Order("id").Find(&channels).Error; err != nil {
		return err
	}
	if len(channels) == 0 {
		return nil
	}
	month := time.Now().In(time.FixedZone("Asia/Shanghai", 8*60*60)).Format("2006-01")
	accounts := make([]InsightsCostAccount, 0, len(channels))
	for _, ch := range channels {
		account := InsightsCostAccountForChannel(ch, ch.GetCPRTelemetry() != nil)
		name := []rune(account.Name)
		account.Name = string(name[:min(len(name), 128)])
		account.ChannelId = nil
		account.IsArchived = true
		account.Status = "archived"
		account.DeletedMonth = month
		accounts = append(accounts, account)
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "account_key"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"channel_id", "name", "platform", "auth_type", "is_archived", "status", "deleted_month", "updated_at",
		}),
	}).CreateInBatches(accounts, 100).Error
}
