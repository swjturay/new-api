package model

import (
	"context"
	"reflect"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"gorm.io/gorm"
)

type ChannelCPRTelemetry struct {
	AccountID                   string   `json:"account_id"`
	AccountName                 string   `json:"account_name"`
	AccountNotes                string   `json:"account_notes"`
	AccountEmail                string   `json:"account_email"`
	PlanType                    string   `json:"plan_type"`
	PlanTypeDisplay             string   `json:"plan_type_display"`
	ProxyName                   string   `json:"proxy_name"`
	Status                      string   `json:"status"`
	ScheduleDuty                string   `json:"schedule_duty,omitempty"`
	Enabled                     bool     `json:"enabled"`
	LimitReached                bool     `json:"limit_reached"`
	ErrorReason                 string   `json:"error_reason"`
	ErrorMessage                string   `json:"error_message"`
	WeeklyUsedPercent           *float64 `json:"weekly_used_percent"`
	WeeklyResetAt               int64    `json:"weekly_reset_at"`
	WeeklyResetAtDisplay        string   `json:"weekly_reset_at_display"`
	CreditsBalance              string   `json:"credits_balance"`
	HasCredits                  bool     `json:"has_credits"`
	AccessTokenExpiresAt        int64    `json:"access_token_expires_at"`
	AccessTokenExpiresAtDisplay string   `json:"access_token_expires_at_display"`
	InFlight                    int      `json:"in_flight"`
	ProtectionRulesCount        int      `json:"protection_rules_count"`
	RateLimitedUntil            string   `json:"rate_limited_until"`
	Requests1h                  int64    `json:"requests_1h"`
	Overload1h                  int64    `json:"overload_1h"`
	OverloadRate1h              *float64 `json:"overload_rate_1h"`
	SyncedAt                    int64    `json:"synced_at"`
	SyncError                   string   `json:"sync_error"`
}

func (channel *Channel) GetCPRTelemetry() *ChannelCPRTelemetry {
	if channel.OtherInfo == "" {
		return nil
	}
	info, err := channel.rawOtherInfo()
	if err != nil {
		return nil
	}
	raw := info["cpr_telemetry"]
	var telemetry *ChannelCPRTelemetry
	if raw == nil || common.Unmarshal(raw, &telemetry) != nil {
		return nil
	}
	return telemetry
}

func (t *ChannelCPRTelemetry) IsUnschedulable() bool {
	switch t.Status {
	case "quota_exhausted", "quota_paused", "disabled", "error", "off_duty":
		return true
	}
	return false
}

func (t *ChannelCPRTelemetry) balanceDetail() *ChannelBalanceDetail {
	detail := &ChannelBalanceDetail{}
	detail.Windows = []jsplugin.BalanceWindow{}
	if t.WeeklyUsedPercent != nil {
		detail.Windows = append(detail.Windows, jsplugin.BalanceWindow{Name: map[string]string{"en": "Weekly quota", "zh": "周额度"}, Used: *t.WeeklyUsedPercent, Limit: 100, Unit: "%", ResetAt: t.WeeklyResetAt})
	}
	if t.IsUnschedulable() {
		detail.Error = "CPR account " + t.Status
	}
	return detail
}

// A later balance query can replace CPR's balance while leaving its telemetry
// intact. Preserve that independent result when removing the CPR linkage.
func removeCPRTelemetry(info map[string]common.RawMessage) {
	snapshot, ok := info["cpr_telemetry"]
	if !ok {
		return
	}
	delete(info, "cpr_telemetry")
	var telemetry ChannelCPRTelemetry
	var detail ChannelBalanceDetail
	if common.Unmarshal(snapshot, &telemetry) == nil &&
		common.Unmarshal(info[channelBalanceDetailKey], &detail) == nil &&
		reflect.DeepEqual(&detail, telemetry.balanceDetail()) {
		delete(info, channelBalanceDetailKey)
	}
}

// KeepStoredCPRTelemetry merges server-owned fields from the locked row.
func (channel *Channel) KeepStoredCPRTelemetry(stored *Channel) error {
	channel.CPRTelemetry = nil
	if channel.OtherInfo == "" && stored != nil {
		channel.OtherInfo = stored.OtherInfo
	}
	if channel.OtherInfo == "" {
		return nil
	}
	submitted, err := channel.rawOtherInfo()
	if err != nil {
		return err
	}
	delete(submitted, "cpr_telemetry")
	delete(submitted, channelBalanceDetailKey)
	if stored != nil {
		previous, err := stored.rawOtherInfo()
		if err != nil {
			return err
		}
		if channel.ChannelInfo.IsMultiKey || stored.ChannelInfo.IsMultiKey ||
			channel.Key != "" && channel.Key != stored.Key ||
			channel.BaseURL != nil && (stored.BaseURL == nil || *channel.BaseURL != *stored.BaseURL) {
			removeCPRTelemetry(previous)
		}
		for _, key := range []string{"cpr_telemetry", channelBalanceDetailKey} {
			if value, ok := previous[key]; ok {
				submitted[key] = value
			}
		}
	}
	return channel.setRawOtherInfo(submitted)
}

func (channel *Channel) clearCPRTelemetry() error {
	if channel.OtherInfo == "" {
		return nil
	}
	info, err := channel.rawOtherInfo()
	if err != nil {
		return err
	}
	if _, ok := info["cpr_telemetry"]; !ok {
		return nil
	}
	removeCPRTelemetry(info)
	return channel.setRawOtherInfo(info)
}

func (channel *Channel) sameCPRIdentity(other *Channel) bool {
	return channel.Key == other.Key && channel.ChannelInfo.IsMultiKey == other.ChannelInfo.IsMultiKey &&
		reflect.DeepEqual(channel.BaseURL, other.BaseURL) && channel.GetBaseURL() == other.GetBaseURL()
}

// UpdateChannelCPRTelemetry writes the snapshot and balance together. Preserve
// unrelated JSON verbatim, including integers that cannot round trip via float64.
func UpdateChannelCPRTelemetry(ctx context.Context, observed *Channel, telemetry *ChannelCPRTelemetry) (written bool, err error) {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		lock := sqliteChannelKeyLock(observed.Id)
		lock.Lock()
		defer lock.Unlock()
	}
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var stored Channel
		if err := lockForUpdate(tx).First(&stored, observed.Id).Error; err != nil {
			return err
		}
		if !stored.sameCPRIdentity(observed) {
			return nil
		}
		updates := map[string]any{}
		if telemetry == nil {
			// A different sync may have written a newer snapshot since matching.
			if stored.OtherInfo != observed.OtherInfo {
				return nil
			}
			if err := stored.clearCPRTelemetry(); err != nil {
				return err
			}
		} else {
			if stored.ChannelInfo.IsMultiKey {
				return nil
			}
			info, err := stored.rawOtherInfo()
			if err != nil {
				return err
			}
			info["cpr_telemetry"], err = common.Marshal(telemetry)
			if err != nil {
				return err
			}
			info[channelBalanceDetailKey], err = common.Marshal(telemetry.balanceDetail())
			if err != nil {
				return err
			}
			if err := stored.setRawOtherInfo(info); err != nil {
				return err
			}
			updates["balance_updated_time"] = telemetry.SyncedAt
		}
		updates["other_info"] = stored.OtherInfo
		written = true
		return tx.Model(&stored).Updates(updates).Error
	})
	return written && err == nil, err
}
