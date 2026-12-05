package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

const (
	zhipuLogReadTimeout  = 2 * time.Second
	zhipuProbeTimeout    = 15 * time.Second
	zhipuSyncConcurrency = 4
)

type ZhipuStatus struct {
	Configured      bool   `json:"configured"`
	Enabled         bool   `json:"enabled"`
	AutoLinkage     bool   `json:"auto_linkage"`
	IntervalSeconds int    `json:"interval_seconds"`
	ChannelCount    int    `json:"channel_count"`
	LastSyncedAt    int64  `json:"last_synced_at"`
	LastError       string `json:"last_error"`
}

type ZhipuSyncSummary struct {
	Enabled      bool     `json:"enabled"`
	Synced       int      `json:"synced"`
	AutoDisabled int      `json:"auto_disabled"`
	AutoEnabled  int      `json:"auto_enabled"`
	SyncedAt     int64    `json:"synced_at"`
	Errors       []string `json:"errors"`
	quotaHandled bool
}

type zhipuSync struct {
	enabled, autoLinkage bool
	interval             int
	probes               singleflight.Group
	slots                chan struct{}
	sqliteWrites         sync.Mutex

	mu           sync.Mutex
	lastSyncedAt int64
	lastError    string
}

var zhipu = &zhipuSync{enabled: true, autoLinkage: true, interval: 300, slots: make(chan struct{}, zhipuSyncConcurrency)}

var (
	ErrZhipuSyncDisabled = errors.New("Zhipu telemetry sync is disabled")
	ErrZhipuUnmatched    = errors.New("channel is not a Zhipu Coding Plan channel")
	errZhipuChanged      = errors.New("Zhipu channel changed during sync")
)

func ConfigureZhipuTelemetry() {
	zhipu = &zhipuSync{
		enabled:     common.GetEnvOrDefaultBool("ZHIPU_SYNC_ENABLED", true),
		autoLinkage: common.GetEnvOrDefaultBool("ZHIPU_SYNC_AUTO_LINKAGE", true),
		interval:    int(min(int64(max(60, common.GetEnvOrDefault("ZHIPU_SYNC_INTERVAL_SECONDS", 300))), math.MaxInt64/int64(time.Second))),
		slots:       make(chan struct{}, zhipuSyncConcurrency),
	}
}

func IsZhipuCodingPlanChannel(ch *model.Channel) bool {
	if ch == nil || ch.ChannelInfo.IsMultiKey || ch.Type != constant.ChannelTypeZhipu_v4 {
		return false
	}
	base := strings.TrimSpace(ch.GetBaseURL())
	if base == "glm-coding-plan" || base == "glm-coding-plan-international" {
		return true
	}
	u, err := url.Parse(base)
	if err != nil || !strings.Contains(u.Path, "/api/coding") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "open.bigmodel.cn", "bigmodel.cn", "api.z.ai":
		return true
	default:
		return false
	}
}

func GetZhipuStatus(ctx context.Context) (ZhipuStatus, error) {
	s := zhipu
	var candidates []model.Channel
	if err := model.DB.WithContext(ctx).Select("type", "base_url", "channel_info").
		Where("type = ?", constant.ChannelTypeZhipu_v4).Find(&candidates).Error; err != nil {
		return ZhipuStatus{}, errors.New("failed to read Zhipu channels")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	status := ZhipuStatus{Configured: true, Enabled: s.enabled, AutoLinkage: s.autoLinkage, IntervalSeconds: s.interval, LastSyncedAt: s.lastSyncedAt, LastError: s.lastError}
	for i := range candidates {
		if IsZhipuCodingPlanChannel(&candidates[i]) {
			status.ChannelCount++
		}
	}
	return status, nil
}

func zhipuRedactor(key string) *strings.Replacer {
	trimmed := strings.TrimSpace(key)
	secrets := []string{key, trimmed, url.QueryEscape(key), url.QueryEscape(trimmed), url.PathEscape(key), url.PathEscape(trimmed)}
	slices.SortStableFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	var replacements []string
	for _, secret := range secrets {
		if secret != "" {
			replacements = append(replacements, secret, "[redacted]")
		}
	}
	return strings.NewReplacer(replacements...)
}

// zhipuQuotaScope accepts only credentials and scopes the quota probe can
// reproduce. Request-specific scopes may refer to a different subscription.
func zhipuQuotaScope(ch *model.Channel) (organization, project string, ok bool) {
	if ch.HeaderOverride == nil || *ch.HeaderOverride == "" {
		return "", "", true
	}
	var headers map[string]any
	if common.UnmarshalJsonStr(*ch.HeaderOverride, &headers) != nil {
		return "", "", false
	}
	seen := make(map[string]bool, 3)
	for name, raw := range headers {
		name = strings.ToLower(strings.TrimSpace(name))
		switch name {
		case "authorization", "bigmodel-organization", "bigmodel-project":
		default:
			// Passthrough rules may allow the request to supply quota scope.
			if name == "*" || strings.HasPrefix(name, "re:") || strings.HasPrefix(name, "regex:") {
				return "", "", false
			}
			continue
		}
		value, valid := raw.(string)
		if !valid || seen[name] || strings.ContainsAny(value, "{}") {
			return "", "", false
		}
		seen[name] = true
		value = strings.TrimSpace(value)
		switch name {
		case "authorization":
			key := strings.TrimSpace(ch.Key)
			if value == "" || value != key && value != "Bearer "+key {
				return "", "", false
			}
		case "bigmodel-organization":
			organization = value
		case "bigmodel-project":
			project = value
		}
	}
	return organization, project, true
}

func fetchZhipuTelemetry(ctx context.Context, ch *model.Channel) (*model.ChannelZhipuTelemetry, error) {
	base := strings.TrimSpace(ch.GetBaseURL())
	u, _ := url.Parse(base)
	host := "open.bigmodel.cn"
	if base == "glm-coding-plan-international" || u != nil && strings.EqualFold(u.Hostname(), "api.z.ai") {
		host = "api.z.ai"
	}
	endpoint := "https://" + host + "/api/monitor/usage/quota/limit"
	organization, project, ok := zhipuQuotaScope(ch)
	if !ok {
		return nil, ErrZhipuUnmatched
	}
	if organization != "" {
		endpoint += "?type=2"
	}
	key := strings.TrimSpace(ch.Key)
	if key == "" {
		return nil, errors.New("Zhipu channel has no API key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("invalid Zhipu quota request")
	}
	req.Header.Set("Authorization", key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", "en-US,en")
	if organization != "" {
		req.Header.Set("bigmodel-organization", organization)
	}
	if project != "" {
		req.Header.Set("bigmodel-project", project)
	}
	var setting dto.ChannelSettings
	if ch.Setting != nil && *ch.Setting != "" && common.UnmarshalJsonStr(*ch.Setting, &setting) != nil {
		return nil, errors.New("invalid Zhipu channel settings")
	}
	baseClient, err := GetHttpClientWithProxySettings(setting.Proxy, setting)
	if err != nil {
		return nil, errors.New("invalid Zhipu channel proxy")
	}
	client := *baseClient
	client.Timeout = zhipuProbeTimeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Zhipu quota request failed")
	}
	defer resp.Body.Close()

	redact := zhipuRedactor(ch.Key)
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		t := ch.GetZhipuTelemetry()
		if t == nil {
			t = &model.ChannelZhipuTelemetry{}
		}
		t.Status = "auth_error"
		t.SyncError = redact.Replace(fmt.Sprintf("Authentication failed (HTTP %d)", resp.StatusCode))
		t.PlanLevel = redact.Replace(t.PlanLevel)
		t.QuotaMode = redact.Replace(t.QuotaMode)
		for _, w := range []*model.ZhipuQuotaWindow{t.Window5h, t.WindowWeekly} {
			if w != nil {
				w.ResetAtDisplay = redact.Replace(w.ResetAtDisplay)
			}
		}
		if t.WindowMonthly != nil {
			t.WindowMonthly.ResetAtDisplay = redact.Replace(t.WindowMonthly.ResetAtDisplay)
			for i := range t.WindowMonthly.UsageDetails {
				d := &t.WindowMonthly.UsageDetails[i]
				d.ModelCode = redact.Replace(d.ModelCode)
			}
		}
		return t, nil
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, fmt.Errorf("Zhipu quota endpoint returned HTTP %d", resp.StatusCode)
	}

	const maxBody = 256 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return nil, errors.New("failed to read Zhipu quota response")
	}
	return parseZhipuTelemetry(body, redact)
}

func zhipuNumber(raw common.RawMessage) *float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(strings.Trim(string(raw), "\"")), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func parseZhipuTelemetry(body []byte, redact *strings.Replacer) (*model.ChannelZhipuTelemetry, error) {
	var payload struct {
		Success *bool
		Code    common.RawMessage
		Data    struct {
			Level, PlanLevel string
			Limits           []struct {
				Type                                                            string
				Unit, Percentage, CurrentValue, Usage, Remaining, NextResetTime common.RawMessage
				UsageDetails                                                    []struct {
					ModelCode string
					Usage     common.RawMessage
				}
			}
		}
	}
	if common.Unmarshal(body, &payload) != nil {
		return nil, errors.New("invalid Zhipu quota response")
	}
	if code := zhipuNumber(payload.Code); payload.Success != nil && !*payload.Success ||
		len(payload.Code) != 0 && (code == nil || *code != http.StatusOK) {
		return nil, errors.New("Zhipu quota request was rejected")
	}
	level := strings.TrimSpace(redact.Replace(payload.Data.Level))
	if level == "" {
		level = strings.TrimSpace(redact.Replace(payload.Data.PlanLevel))
	}
	t := &model.ChannelZhipuTelemetry{PlanLevel: level, Status: "normal"}
	type quotaEntry struct {
		reset  time.Time
		window *model.ZhipuQuotaWindow
	}
	family := "CREDIT_LIMIT"
	t.QuotaMode = "credit"
	for i := range payload.Data.Limits {
		item := &payload.Data.Limits[i]
		item.Type = strings.ToUpper(strings.TrimSpace(item.Type))
		if item.Type == "TOKENS_LIMIT" {
			family = item.Type
			t.QuotaMode = "token"
		}
	}
	var unclassified []quotaEntry
	for _, item := range payload.Data.Limits {
		if item.Type != family && item.Type != "TIME_LIMIT" {
			continue
		}
		percent := zhipuNumber(item.Percentage)
		var unit int
		var unitErr error
		if len(item.Unit) != 0 {
			unit, unitErr = strconv.Atoi(strings.TrimSpace(strings.Trim(string(item.Unit), "\"")))
		}
		if percent == nil || *percent < 0 || *percent > 100 {
			if item.Type == family {
				return nil, errors.New("invalid Zhipu quota percentage")
			}
			continue
		}
		if item.Type == family && (unitErr != nil || unit != 0 && unit != 3 && unit != 6) {
			return nil, errors.New("unknown Zhipu quota window unit")
		}
		resetValue := strings.TrimSpace(strings.Trim(string(item.NextResetTime), "\""))
		reset, _ := time.Parse(time.RFC3339, resetValue)
		if ms, err := strconv.ParseInt(resetValue, 10, 64); err == nil && ms > 0 {
			reset = time.UnixMilli(ms)
		}
		w := &model.ZhipuQuotaWindow{
			UsedPercent: *percent, Used: zhipuNumber(item.CurrentValue),
			Limit: zhipuNumber(item.Usage), Remaining: zhipuNumber(item.Remaining),
		}
		if !reset.IsZero() {
			w.ResetAt = reset.Unix()
			w.ResetAtDisplay = redact.Replace(reset.In(cprZone).Format(time.DateTime))
		}
		switch {
		case item.Type == "TIME_LIMIT":
			if unit != 5 || t.WindowMonthly != nil {
				continue
			}
			monthly := &model.ZhipuMCPWindow{UsedPercent: w.UsedPercent, ResetAt: w.ResetAt, ResetAtDisplay: w.ResetAtDisplay}
			if w.Used != nil {
				monthly.Used = *w.Used
			}
			if w.Limit != nil {
				monthly.Limit = *w.Limit
			}
			if w.Remaining != nil {
				monthly.Remaining = *w.Remaining
			}
			for _, detail := range item.UsageDetails {
				if usage := zhipuNumber(detail.Usage); usage != nil {
					monthly.UsageDetails = append(monthly.UsageDetails, model.ZhipuMCPUsageDetail{ModelCode: redact.Replace(detail.ModelCode), Usage: *usage})
				}
			}
			t.WindowMonthly = monthly
		case unit == 0:
			unclassified = append(unclassified, quotaEntry{reset: reset, window: w})
		case unit == 3 && t.Window5h == nil:
			t.Window5h = w
		case unit == 6 && t.WindowWeekly == nil:
			t.WindowWeekly = w
		default:
			return nil, errors.New("duplicate Zhipu quota window unit")
		}
	}
	slices.SortStableFunc(unclassified, func(a, b quotaEntry) int {
		return a.reset.Compare(b.reset)
	})
	for _, entry := range unclassified {
		switch {
		case t.Window5h == nil:
			t.Window5h = entry.window
		case t.WindowWeekly == nil:
			t.WindowWeekly = entry.window
		default:
			return nil, errors.New("ambiguous Zhipu quota windows")
		}
	}
	switch {
	case t.Window5h == nil && t.WindowWeekly == nil:
		return nil, errors.New("Zhipu quota response contained no usable quota windows")
	case t.WindowWeekly != nil && t.WindowWeekly.UsedPercent >= 100:
		t.Status = "quota_weekly_exhausted"
	case t.Window5h != nil && t.Window5h.UsedPercent >= 100:
		t.Status = "quota_5h_exhausted"
	}
	return t, nil
}

type zhipuLogCounts struct {
	ChannelID     int
	OK, RateLimit int64
}

func zhipuRateLimitCounts(ctx context.Context, ids []int, now int64) (map[int]zhipuLogCounts, error) {
	counts := make(map[int]zhipuLogCounts, len(ids))
	for batch := range slices.Chunk(ids, 500) {
		if model.LOG_DB == nil {
			return nil, errors.New("failed to read Zhipu channel log counts")
		}
		var rows []zhipuLogCounts
		err := model.LOG_DB.WithContext(ctx).Model(&model.Log{}).Select(
			`channel_id, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS ok,
SUM(CASE WHEN type = ? AND (LOWER(content) LIKE ? OR LOWER(content) LIKE ?
OR LOWER(content) LIKE ? OR LOWER(content) LIKE ? OR LOWER(content) LIKE ?
OR LOWER(content) LIKE ? OR LOWER(content) LIKE ? OR LOWER(content) LIKE ? OR LOWER(content) LIKE ?) THEN 1 ELSE 0 END) AS rate_limit`,
			model.LogTypeConsume, model.LogTypeError, "%429%", "%1302%", "%1303%", "%1305%", "%速率限制%", "%访问量过大%",
			"%rate limit%", "%too many requests%", "%overloaded%").
			Where("channel_id IN ? AND created_at >= ? AND type IN ?", batch, now-3600, []int{model.LogTypeConsume, model.LogTypeError}).
			Group("channel_id").Scan(&rows).Error
		if err != nil {
			return nil, errors.New("failed to read Zhipu channel log counts")
		}
		for _, r := range rows {
			counts[r.ChannelID] = r
		}
	}
	return counts, nil
}

type zhipuProbeResult struct {
	synced       bool
	transition   int
	quotaHandled bool
}

func (s *zhipuSync) probe(ctx context.Context, ch *model.Channel, counts zhipuLogCounts) (zhipuProbeResult, error) {
	// Coalesce only observations of the same channel configuration. An edit
	// followed by an immediate refresh must probe the new credential and plan.
	identity, err := common.Marshal([]any{ch.Id, ch.Type, ch.Key, ch.BaseURL, ch.HeaderOverride, ch.Setting})
	if err != nil {
		return zhipuProbeResult{}, errors.New("invalid Zhipu channel configuration")
	}
	result := s.probes.DoChan(string(identity), func() (any, error) {
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), zhipuProbeTimeout)
		defer cancel()
		select {
		case <-probeCtx.Done():
			return zhipuProbeResult{}, probeCtx.Err()
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		}
		observedAt := time.Now().UnixNano()
		t, err := fetchZhipuTelemetry(probeCtx, ch)
		if err != nil {
			return zhipuProbeResult{}, err
		}
		t.ObservedAtUnixNano = observedAt
		t.SyncedAt = time.Now().Unix()
		t.Requests1h = counts.OK + counts.RateLimit
		t.RateLimit1h = counts.RateLimit
		if t.Requests1h > 0 {
			rate := math.Round(1000*float64(counts.RateLimit)/float64(t.Requests1h)) / 10
			t.RateLimitRate1h = &rate
		} else {
			t.RateLimitRate1h = nil
		}

		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			s.sqliteWrites.Lock()
			defer s.sqliteWrites.Unlock()
		}
		var status int
		var reason string
		if s.autoLinkage {
			var window *model.ZhipuQuotaWindow
			switch t.Status {
			case "normal":
				status, reason = common.ChannelStatusEnabled, "Zhipu Coding Plan quota recovered"
			case "quota_5h_exhausted":
				status, reason, window = common.ChannelStatusAutoDisabled, "Zhipu Coding Plan 5h quota exhausted", t.Window5h
			case "quota_weekly_exhausted":
				status, reason, window = common.ChannelStatusAutoDisabled, "Zhipu Coding Plan weekly quota exhausted", t.WindowWeekly
			case "auth_error":
				status, reason = common.ChannelStatusAutoDisabled, "Zhipu Coding Plan: "+t.SyncError
			}
			if window != nil && window.ResetAtDisplay != "" {
				reason += " (resets " + window.ResetAtDisplay + " CST)"
			}
		}

		outcome, err := model.CommitZhipuObservation(probeCtx, ch, t, status, zhipuRedactor(ch.Key).Replace(reason))
		if err != nil {
			return zhipuProbeResult{}, errors.New("failed to store Zhipu telemetry and routing status")
		}
		if !outcome.Written {
			return zhipuProbeResult{}, errZhipuChanged
		}
		return zhipuProbeResult{synced: true, transition: outcome.Transition, quotaHandled: outcome.DisabledByZhipu}, nil
	})
	select {
	case <-ctx.Done():
		return zhipuProbeResult{}, ctx.Err()
	case completed := <-result:
		return completed.Val.(zhipuProbeResult), completed.Err
	}
}

func SyncZhipuTelemetry(ctx context.Context, channelID int) (ZhipuSyncSummary, error) {
	return zhipu.sync(ctx, channelID, nil)
}

func (s *zhipuSync) sync(ctx context.Context, channelID int, relayKey *string) (result ZhipuSyncSummary, err error) {
	result = ZhipuSyncSummary{Enabled: s.enabled, Errors: []string{}}
	if !s.enabled {
		result.Errors = append(result.Errors, ErrZhipuSyncDisabled.Error())
		return result, ErrZhipuSyncDisabled
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			if len(result.Errors) == 0 {
				result.Errors = append(result.Errors, err.Error())
			}
			s.lastError = err.Error()
		} else {
			s.lastError = ""
		}
		if result.Synced > 0 {
			s.lastSyncedAt = max(s.lastSyncedAt, result.SyncedAt)
		}
	}()

	var channels []model.Channel
	query := model.DB.WithContext(ctx).Select("id", "type", "base_url", "key", "setting", "other_info", "channel_info", "header_override")
	if channelID == 0 {
		query = query.Where("type = ? OR other_info LIKE ?", constant.ChannelTypeZhipu_v4, "%\"zhipu_telemetry\"%")
	} else {
		query = query.Where("id = ?", channelID)
	}
	if err := query.Order("id").Find(&channels).Error; err != nil {
		return result, errors.New("failed to read Zhipu channels")
	}
	if channelID != 0 && len(channels) == 0 {
		return result, gorm.ErrRecordNotFound
	}

	var ids []int
	var candidates []*model.Channel
	for i := range channels {
		ch := &channels[i]
		_, _, scopeOK := zhipuQuotaScope(ch)
		if scopeOK && IsZhipuCodingPlanChannel(ch) && (relayKey == nil || strings.TrimSpace(ch.Key) == strings.TrimSpace(*relayKey)) {
			ids = append(ids, ch.Id)
			candidates = append(candidates, ch)
			continue
		}
		if channelID != 0 {
			return result, ErrZhipuUnmatched
		}
		if strings.Contains(ch.OtherInfo, `"zhipu_telemetry"`) {
			if _, err := model.CommitZhipuObservation(ctx, ch, nil, 0, ""); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("channel %d: failed to clear Zhipu telemetry", ch.Id))
			}
		}
	}

	failed := len(result.Errors) > 0
	logCtx, cancelLogRead := context.WithTimeout(ctx, zhipuLogReadTimeout)
	counts, logErr := zhipuRateLimitCounts(logCtx, ids, time.Now().Unix())
	cancelLogRead()
	if logErr != nil {
		result.Errors = append(result.Errors, logErr.Error())
		logger.LogWarn(ctx, common.LogText("failed to read Zhipu channel log counts"))
	}
	type probeOutcome struct {
		zhipuProbeResult
		err error
	}
	outcomes := make([]probeOutcome, len(candidates))
	var workers errgroup.Group
	workers.SetLimit(zhipuSyncConcurrency)
	for i, ch := range candidates {
		if ctx.Err() != nil {
			break
		}
		workers.Go(func() error {
			outcomes[i].zhipuProbeResult, outcomes[i].err = s.probe(ctx, ch, counts[ch.Id])
			return nil
		})
	}
	_ = workers.Wait()
	for i, outcome := range outcomes {
		result.quotaHandled = result.quotaHandled || outcome.quotaHandled
		if outcome.synced {
			result.Synced++
		}
		switch outcome.transition {
		case common.ChannelStatusAutoDisabled:
			result.AutoDisabled++
		case common.ChannelStatusEnabled:
			result.AutoEnabled++
		}
		if outcome.err != nil {
			failed = true
			message := fmt.Sprintf("channel %d: %s", candidates[i].Id, outcome.err)
			result.Errors = append(result.Errors, zhipuRedactor(candidates[i].Key).Replace(message))
		}
	}
	if result.Synced > 0 {
		result.SyncedAt = time.Now().Unix()
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if failed {
		return result, errors.New(strings.Join(result.Errors, ", "))
	}
	return result, nil
}

func RunZhipuTelemetrySync() {
	s := zhipu
	if !s.enabled {
		return
	}
	time.Sleep(10 * time.Second)
	ticker := time.NewTicker(time.Duration(s.interval) * time.Second)
	defer ticker.Stop()
	for {
		_, _ = s.sync(context.Background(), 0, nil)
		<-ticker.C
	}
}
