package model

import (
	"context"
	"reflect"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"gorm.io/gorm"
)

const (
	channelZhipuTelemetryKey    = "zhipu_telemetry"
	channelZhipuAutoDisabledKey = "zhipu_auto_disabled"
)

type ChannelZhipuTelemetry struct {
	PlanLevel          string            `json:"plan_level"`
	QuotaMode          string            `json:"quota_mode"`
	Status             string            `json:"status"`
	Window5h           *ZhipuQuotaWindow `json:"window_5h,omitempty"`
	WindowWeekly       *ZhipuQuotaWindow `json:"window_weekly,omitempty"`
	WindowMonthly      *ZhipuMCPWindow   `json:"window_monthly,omitempty"`
	Requests1h         int64             `json:"requests_1h"`
	RateLimit1h        int64             `json:"rate_limit_1h"`
	RateLimitRate1h    *float64          `json:"rate_limit_rate_1h,omitempty"`
	ObservedAtUnixNano int64             `json:"observed_at_unix_nano,omitempty"`
	SyncedAt           int64             `json:"synced_at"`
	SyncError          string            `json:"sync_error,omitempty"`
}

type ZhipuQuotaWindow struct {
	UsedPercent    float64  `json:"used_percent"`
	Used           *float64 `json:"used,omitempty"`
	Limit          *float64 `json:"limit,omitempty"`
	Remaining      *float64 `json:"remaining,omitempty"`
	ResetAt        int64    `json:"reset_at,omitempty"`
	ResetAtDisplay string   `json:"reset_at_display,omitempty"`
}

type ZhipuMCPWindow struct {
	UsedPercent    float64               `json:"used_percent"`
	Used           float64               `json:"used"`
	Limit          float64               `json:"limit"`
	Remaining      float64               `json:"remaining"`
	ResetAt        int64                 `json:"reset_at,omitempty"`
	ResetAtDisplay string                `json:"reset_at_display,omitempty"`
	UsageDetails   []ZhipuMCPUsageDetail `json:"usage_details,omitempty"`
}

type ZhipuMCPUsageDetail struct {
	ModelCode string  `json:"model_code"`
	Usage     float64 `json:"usage"`
}

func (channel *Channel) GetZhipuTelemetry() *ChannelZhipuTelemetry {
	info, err := channel.rawOtherInfo()
	if err != nil {
		return nil
	}
	var telemetry *ChannelZhipuTelemetry
	if raw := info[channelZhipuTelemetryKey]; raw == nil || common.Unmarshal(raw, &telemetry) != nil {
		return nil
	}
	return telemetry
}

func (t *ChannelZhipuTelemetry) balanceDetail() *ChannelBalanceDetail {
	detail := &ChannelBalanceDetail{}
	detail.Windows = []jsplugin.BalanceWindow{}
	if w := t.Window5h; w != nil {
		detail.Windows = append(detail.Windows, jsplugin.BalanceWindow{Name: map[string]string{"en": "5h quota", "zh": "5小时额度"}, Used: w.UsedPercent, Limit: 100, Unit: "%", ResetAt: w.ResetAt})
	}
	if w := t.WindowWeekly; w != nil {
		detail.Windows = append(detail.Windows, jsplugin.BalanceWindow{Name: map[string]string{"en": "Weekly quota", "zh": "周额度"}, Used: w.UsedPercent, Limit: 100, Unit: "%", ResetAt: w.ResetAt})
	}
	switch t.Status {
	case "quota_5h_exhausted", "quota_weekly_exhausted":
		detail.Error = "Zhipu Coding Plan " + t.Status
	case "auth_error":
		detail.Error = t.SyncError
	}
	return detail
}

func removeZhipuTelemetry(info map[string]common.RawMessage) bool {
	raw, ok := info[channelZhipuTelemetryKey]
	_, owned := info[channelZhipuAutoDisabledKey]
	delete(info, channelZhipuAutoDisabledKey)
	if !ok {
		return owned
	}
	delete(info, channelZhipuTelemetryKey)
	var telemetry *ChannelZhipuTelemetry
	var detail ChannelBalanceDetail
	if common.Unmarshal(raw, &telemetry) == nil && telemetry != nil &&
		common.Unmarshal(info[channelBalanceDetailKey], &detail) == nil &&
		reflect.DeepEqual(&detail, telemetry.balanceDetail()) {
		delete(info, channelBalanceDetailKey)
	}
	return true
}

// KeepStoredZhipuTelemetry runs after the CPR merge, which already restores the
// stored balance detail. An omitted editable field keeps its stored value.
func (channel *Channel) KeepStoredZhipuTelemetry(stored *Channel) error {
	channel.ZhipuTelemetry = nil
	if channel.OtherInfo == "" && stored != nil {
		channel.OtherInfo = stored.OtherInfo
	}
	if channel.OtherInfo == "" {
		return nil
	}
	info, err := channel.rawOtherInfo()
	if err != nil {
		return err
	}
	delete(info, channelZhipuTelemetryKey)
	delete(info, channelZhipuAutoDisabledKey)
	if stored != nil {
		previous, err := stored.rawOtherInfo()
		if err != nil {
			return err
		}
		if snapshot, ok := previous[channelZhipuTelemetryKey]; ok {
			info[channelZhipuTelemetryKey] = snapshot
			if detail, ok := previous[channelBalanceDetailKey]; ok {
				info[channelBalanceDetailKey] = detail
			}
			if marker, ok := previous[channelZhipuAutoDisabledKey]; ok && (channel.Status == 0 || channel.Status == stored.Status) {
				info[channelZhipuAutoDisabledKey] = marker
			}
			if channel.Key != "" && channel.Key != stored.Key ||
				channel.BaseURL != nil && !reflect.DeepEqual(channel.BaseURL, stored.BaseURL) ||
				channel.Type != 0 && channel.Type != stored.Type ||
				channel.HeaderOverride != nil && !reflect.DeepEqual(channel.HeaderOverride, stored.HeaderOverride) ||
				channel.ChannelInfo.IsMultiKey != stored.ChannelInfo.IsMultiKey {
				removeZhipuTelemetry(info)
			}
		}
	}
	return channel.setRawOtherInfo(info)
}

func (channel *Channel) clearZhipuTelemetry() error {
	info, err := channel.rawOtherInfo()
	if err != nil {
		return err
	}
	if removeZhipuTelemetry(info) {
		return channel.setRawOtherInfo(info)
	}
	return nil
}

func (channel *Channel) sameZhipuIdentity(other *Channel) bool {
	return channel.Type == other.Type && channel.sameCPRIdentity(other) &&
		reflect.DeepEqual(channel.HeaderOverride, other.HeaderOverride) &&
		reflect.DeepEqual(channel.Setting, other.Setting)
}

// ZhipuObservationResult reports what committed, including whether this
// observation confirmed a disable owned by Zhipu linkage.
type ZhipuObservationResult struct {
	Written         bool
	Transition      int
	DisabledByZhipu bool
}

// CommitZhipuObservation publishes a snapshot and its routing effects together.
// A nil snapshot conditionally clears obsolete data. A zero target only stores
// telemetry. Observations are ordered by probe start, before the upstream call.
func CommitZhipuObservation(ctx context.Context, observed *Channel, telemetry *ChannelZhipuTelemetry, target int, reason string) (ZhipuObservationResult, error) {
	var outcome ZhipuObservationResult
	if target != 0 && common.MemoryCacheEnabled {
		channelStatusLock.Lock()
		defer channelStatusLock.Unlock()
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		lock := sqliteChannelKeyLock(observed.Id)
		lock.Lock()
		defer lock.Unlock()
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		outcome.Written, err = updateChannelOtherInfo(lockForUpdate(tx).Session(&gorm.Session{}), observed.Id, func(channel *Channel) (map[string]any, error) {
			outcome.Transition, outcome.DisabledByZhipu = 0, false
			if !channel.sameZhipuIdentity(observed) {
				return nil, nil
			}
			if telemetry == nil {
				if channel.OtherInfo != observed.OtherInfo {
					return nil, nil
				}
				return map[string]any{}, channel.clearZhipuTelemetry()
			}
			if channel.ChannelInfo.IsMultiKey {
				return nil, nil
			}
			if previous := channel.GetZhipuTelemetry(); previous != nil &&
				telemetry.ObservedAtUnixNano <= previous.ObservedAtUnixNano {
				return nil, nil
			}

			info, err := channel.rawOtherInfo()
			if err != nil {
				return nil, err
			}
			var statusReason string
			_ = common.Unmarshal(info["status_reason"], &statusReason)
			owned := channel.Status == common.ChannelStatusAutoDisabled &&
				string(info[channelZhipuAutoDisabledKey]) == "true" && strings.HasPrefix(statusReason, "Zhipu ")
			if !owned {
				delete(info, channelZhipuAutoDisabledKey)
			}

			if channel.GetAutoBan() {
				switch {
				case target == common.ChannelStatusAutoDisabled && channel.Status == common.ChannelStatusEnabled:
					info[channelZhipuAutoDisabledKey] = common.RawMessage("true")
					outcome.Transition = target
					owned = true
				case target == common.ChannelStatusEnabled && owned:
					delete(info, channelZhipuAutoDisabledKey)
					outcome.Transition = target
					owned = false
				}
				outcome.DisabledByZhipu = target == common.ChannelStatusAutoDisabled && owned
			}

			updates := map[string]any{"balance_updated_time": telemetry.SyncedAt}
			if outcome.Transition != 0 {
				updates["status"] = outcome.Transition
				info["status_reason"], err = common.Marshal(reason)
				if err != nil {
					return nil, err
				}
				info["status_time"], err = common.Marshal(common.GetTimestamp())
				if err != nil {
					return nil, err
				}
			}
			info[channelZhipuTelemetryKey], err = common.Marshal(telemetry)
			if err != nil {
				return nil, err
			}
			info[channelBalanceDetailKey], err = common.Marshal(telemetry.balanceDetail())
			if err != nil {
				return nil, err
			}
			return updates, channel.setRawOtherInfo(info)
		})
		if err != nil || !outcome.Written || outcome.Transition == 0 {
			return err
		}
		return tx.Model(&Ability{}).Where("channel_id = ?", observed.Id).
			Update("enabled", outcome.Transition == common.ChannelStatusEnabled).Error
	})
	if err != nil {
		return ZhipuObservationResult{}, err
	}
	if outcome.Transition != 0 {
		if common.MemoryCacheEnabled {
			InitChannelCache()
		}
		BumpSyncTopic(SyncTopicChannels)
	}
	return outcome, nil
}
