package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type CPRStatus struct {
	Configured      bool   `json:"configured"`
	AutoLinkage     bool   `json:"auto_linkage"`
	IntervalSeconds int    `json:"interval_seconds"`
	LastSyncedAt    int64  `json:"last_synced_at"`
	LastError       string `json:"last_error"`
}

type CPRSyncSummary struct {
	Enabled      bool     `json:"enabled"`
	Synced       int      `json:"synced"`
	AutoDisabled int      `json:"auto_disabled"`
	AutoEnabled  int      `json:"auto_enabled"`
	Unmatched    int      `json:"unmatched"`
	SyncedAt     int64    `json:"synced_at"`
	Errors       []string `json:"errors"`
}

type cprSync struct {
	base, key string
	client    *http.Client
	run       sync.Mutex

	mu     sync.RWMutex
	status CPRStatus
}

var cpr = &cprSync{status: CPRStatus{IntervalSeconds: 120}}

func ConfigureCPRTelemetry() {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("CPR_ADMIN_BASE_URL")), "/")
	key := strings.TrimSpace(os.Getenv("CPR_ADMIN_API_KEY"))
	configured := base != "" && key != ""
	cpr = &cprSync{
		base: base, key: key,
		client: &http.Client{
			Timeout: 10 * time.Second,
			// A redirect must never forward the admin credential.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		status: CPRStatus{
			Configured:      configured,
			AutoLinkage:     configured && common.GetEnvOrDefaultBool("CPR_SYNC_AUTO_LINKAGE", true),
			IntervalSeconds: int(min(int64(max(30, common.GetEnvOrDefault("CPR_SYNC_INTERVAL_SECONDS", 120))), int64(math.MaxInt64)/int64(time.Second))),
		},
	}
}
func IsCPRTelemetryConfigured() bool { return cpr.status.Configured }

// IsCPRChannelCandidate reports whether a balance refresh should query CPR.
func IsCPRChannelCandidate(ch *model.Channel) bool {
	if !IsCPRTelemetryConfigured() || ch == nil || ch.ChannelInfo.IsMultiKey {
		return false
	}
	if ch.GetCPRTelemetry() != nil {
		return true
	}
	base, err := url.Parse(cpr.base)
	return err == nil && hasCPRHost(ch, base.Host)
}

func hasCPRHost(ch *model.Channel, host string) bool {
	u, err := url.Parse(ch.GetBaseURL())
	return err == nil && host != "" && strings.EqualFold(u.Host, host)
}

func GetCPRStatus() CPRStatus {
	cpr.mu.RLock()
	defer cpr.mu.RUnlock()
	return cpr.status
}

type cprGroup struct{ ID string }
type cprKey struct {
	Prefix string
	Groups []cprGroup
}
type cprAccount struct {
	ID, Name, Notes, Email                            string
	PlanType, PlanTypeDisplay                         string
	Status, ErrorReason, ErrorMessage                 string
	OutboundProxyID                                   string
	AccessTokenExpiresAt, AccessTokenExpiresAtDisplay string
	Enabled                                           *bool
	Capacity                                          struct{ UsedSlots int }
	Groups                                            []cprGroup
	Quota                                             struct {
		LimitReached     bool
		RateLimitedUntil string
		ProtectionRules  []common.RawMessage
		Credits          struct {
			HasCredits bool
			Balance    string
		}
		Windows []struct {
			AccountWide    bool
			Role           string
			WindowSeconds  int
			UsedPercent    *float64
			ResetAtDisplay string
		}
	}
}

// CPR supplies paging metadata for accounts and may omit it for the other lists.
func fetchCPRItems[T any](ctx context.Context, s *cprSync, endpoint string, size int) ([]T, error) {
	var items []T
	var cursor string
	for page := 1; ; page++ {
		if endpoint == "client-keys" && page > 50 {
			return nil, errors.New("invalid CPR client-keys pagination")
		}
		query := url.Values{"page": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}}
		if endpoint == "client-keys" {
			query = url.Values{"limit": {strconv.Itoa(size)}}
			if cursor != "" {
				query.Set("cursor", cursor)
			} else if page > 1 {
				query.Set("page", strconv.Itoa(page))
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/api/admin/"+endpoint+"?"+query.Encode(), nil)
		if err != nil {
			return nil, errors.New("invalid CPR admin URL")
		}
		req.Header.Set("X-Api-Key", s.key)
		resp, err := s.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("CPR %s request failed", endpoint)
		}
		var result struct {
			Code int
			Data struct {
				Items      []T
				NextCursor string
				Page       struct{ Page, TotalPages int }
			}
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("CPR %s returned HTTP %d", endpoint, resp.StatusCode)
		}
		// Bound each page and keep error responses and credentials out of diagnostics.
		body, err := io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
		resp.Body.Close()
		if err != nil || len(body) > 16<<20 || common.Unmarshal(body, &result) != nil {
			return nil, fmt.Errorf("invalid CPR %s response (page %d)", endpoint, page)
		}
		if result.Code != 200 || result.Data.Items == nil || (result.Data.Page.Page != 0 && result.Data.Page.Page != page) {
			return nil, fmt.Errorf("invalid CPR %s response (page %d)", endpoint, page)
		}
		items = append(items, result.Data.Items...)
		if endpoint == "client-keys" && result.Data.NextCursor != "" {
			if cursor == result.Data.NextCursor {
				return nil, errors.New("invalid CPR client-keys pagination")
			}
			cursor = result.Data.NextCursor
			continue
		}
		if cursor != "" || page >= result.Data.Page.TotalPages {
			return items, nil
		}
		if len(result.Data.Items) == 0 {
			return nil, fmt.Errorf("empty CPR %s page %d", endpoint, page)
		}
	}
}

var cprZone = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("UTC+8", 8*3600)
	}
	return loc
}()

func (a *cprAccount) telemetry(proxy string, now int64, redact *strings.Replacer) *model.ChannelCPRTelemetry {
	t := &model.ChannelCPRTelemetry{
		AccountID:                   redact.Replace(a.ID),
		AccountName:                 redact.Replace(a.Name),
		AccountNotes:                redact.Replace(a.Notes),
		AccountEmail:                redact.Replace(a.Email),
		PlanType:                    redact.Replace(a.PlanType),
		PlanTypeDisplay:             redact.Replace(a.PlanTypeDisplay),
		ProxyName:                   redact.Replace(proxy),
		Enabled:                     *a.Enabled,
		LimitReached:                a.Quota.LimitReached,
		ErrorReason:                 redact.Replace(a.ErrorReason),
		ErrorMessage:                redact.Replace(a.ErrorMessage),
		RateLimitedUntil:            redact.Replace(a.Quota.RateLimitedUntil),
		ProtectionRulesCount:        len(a.Quota.ProtectionRules),
		HasCredits:                  a.Quota.Credits.HasCredits,
		CreditsBalance:              redact.Replace(a.Quota.Credits.Balance),
		InFlight:                    a.Capacity.UsedSlots,
		AccessTokenExpiresAtDisplay: redact.Replace(a.AccessTokenExpiresAtDisplay),
		SyncedAt:                    now,
	}
	switch {
	case !t.Enabled || a.Status == "disabled":
		t.Status = "disabled"
	case a.Status == "quota_exhausted" || t.LimitReached:
		t.Status = "quota_exhausted"
	case a.Status == "error" || t.ErrorReason != "":
		t.Status = "error"
	case t.ProtectionRulesCount > 0 || t.RateLimitedUntil != "":
		t.Status = "protected"
	default:
		t.Status = "normal"
	}
	if ts, err := time.Parse(time.RFC3339, a.AccessTokenExpiresAt); err == nil {
		t.AccessTokenExpiresAt = ts.Unix()
	}
	for _, w := range a.Quota.Windows {
		if w.AccountWide && w.Role == "primary" && w.WindowSeconds == 7*24*3600 {
			t.WeeklyUsedPercent = w.UsedPercent
			t.WeeklyResetAtDisplay = redact.Replace(w.ResetAtDisplay)
			if ts, err := time.ParseInLocation(time.DateTime, w.ResetAtDisplay, cprZone); err == nil {
				t.WeeklyResetAt = ts.Unix()
			}
			break
		}
	}
	return t
}

// A matching host identifies a candidate, but cannot identify a tenant's account.
func matchCPRChannel(ch *model.Channel, host string, keys []cprKey, groups map[string][]*cprAccount) (*cprAccount, bool) {
	candidate := hasCPRHost(ch, host)
	if ch.BaseURL != nil && *ch.BaseURL != "" && !candidate {
		return nil, false
	}
	var matched *cprKey
	for i := range keys {
		k := &keys[i]
		if len(k.Prefix) < 6 || !strings.HasPrefix(strings.TrimSpace(ch.Key), k.Prefix) {
			continue
		}
		if matched != nil {
			return nil, true
		}
		matched = k
	}
	if matched == nil {
		return nil, candidate
	}
	if ch.ChannelInfo.IsMultiKey {
		return nil, true
	}
	var acct *cprAccount
	for _, g := range matched.Groups {
		for _, a := range groups[g.ID] {
			if acct != nil && acct.ID != a.ID {
				return nil, true
			}
			acct = a
		}
	}
	return acct, true
}

type cprLogCounts struct {
	ChannelID    int
	OK, Overload int64
}

func cprOverloadCounts(ctx context.Context, ids []int, now int64) (map[int]cprLogCounts, error) {
	counts := make(map[int]cprLogCounts, len(ids))
	overloadMarker := "LOWER(other) LIKE ? ESCAPE '!'"
	markerPattern := "%pre!_output!_overload%"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		overloadMarker = "positionCaseInsensitive(other, ?) > 0"
		markerPattern = "pre_output_overload"
	}
	for batch := range slices.Chunk(ids, 500) {
		var rows []cprLogCounts
		err := model.LOG_DB.WithContext(ctx).Model(&model.Log{}).Select(
			`channel_id, SUM(CASE WHEN type = ? THEN 1 ELSE 0 END) AS ok,
 SUM(CASE WHEN type = ? AND (LOWER(content) LIKE ? OR `+overloadMarker+`) THEN 1 ELSE 0 END) AS overload`,
			model.LogTypeConsume, model.LogTypeError, "%overloaded%", markerPattern).
			Where("channel_id IN ? AND created_at >= ? AND type IN ?", batch, now-3600, []int{model.LogTypeConsume, model.LogTypeError}).Group("channel_id").Scan(&rows).Error
		if err != nil {
			return nil, errors.New("failed to read CPR channel log counts")
		}
		for _, r := range rows {
			counts[r.ChannelID] = r
		}
	}
	return counts, nil
}

var ErrCPRNotConfigured = errors.New("CPR telemetry is not configured")
var ErrCPRUnmatched = errors.New("channel has no unambiguous CPR account")

func SyncCPRTelemetry(ctx context.Context, channelID int) (CPRSyncSummary, error) {
	s := cpr
	s.run.Lock()
	defer s.run.Unlock()
	return s.sync(ctx, channelID, false)
}

func (s *cprSync) sync(ctx context.Context, channelID int, requireCPRHost bool) (result CPRSyncSummary, err error) {
	result = CPRSyncSummary{Enabled: s.status.Configured, Errors: []string{}}
	if !result.Enabled {
		return result, ErrCPRNotConfigured
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			if len(result.Errors) == 0 {
				result.Errors = append(result.Errors, err.Error())
			}
			s.status.LastError = err.Error()
		} else {
			s.status.LastError = ""
			s.status.LastSyncedAt = result.SyncedAt
		}
	}()
	var channels []model.Channel
	q := model.DB.WithContext(ctx).Select("id", "type", "key", "base_url", "name", "other_info", "channel_info")
	if channelID != 0 {
		q = q.Where("id = ?", channelID)
	}
	if err = q.Find(&channels).Error; err != nil {
		return result, errors.New("failed to read CPR channels")
	}
	if channelID != 0 && len(channels) == 0 {
		return result, gorm.ErrRecordNotFound
	}
	base, err := url.Parse(s.base)
	if err != nil || base.Host == "" {
		return result, errors.New("invalid CPR admin URL")
	}
	if requireCPRHost {
		ch := &channels[0]
		if !hasCPRHost(ch, base.Host) || ch.ChannelInfo.IsMultiKey {
			return result, ErrCPRUnmatched
		}
	}
	keys, err := fetchCPRItems[cprKey](ctx, s, "client-keys", 200)
	if err != nil {
		return result, err
	}
	accounts, err := fetchCPRItems[cprAccount](ctx, s, "accounts", 200)
	if err != nil {
		return result, err
	}
	proxies, err := fetchCPRItems[struct{ ID, Name string }](ctx, s, "proxies", 100)
	if err != nil {
		return result, err
	}
	groups := map[string][]*cprAccount{}
	for i := range accounts {
		a := &accounts[i]
		for _, g := range a.Groups {
			if g.ID != "" {
				groups[g.ID] = append(groups[g.ID], a)
			}
		}
	}
	names := map[string]string{}
	for _, p := range proxies {
		names[p.ID] = p.Name
	}
	matched := map[int]*cprAccount{}
	var ids []int
	for i := range channels {
		ch := &channels[i]
		acct, candidate := matchCPRChannel(ch, base.Host, keys, groups)
		if acct != nil {
			ids = append(ids, ch.Id)
			matched[ch.Id] = acct
			continue
		}
		if candidate || channelID != 0 {
			result.Unmatched++
		}
		if channelID == 0 && ch.GetCPRTelemetry() != nil {
			if _, err := model.UpdateChannelCPRTelemetry(ctx, ch, nil); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("failed to clear CPR telemetry for channel %d", ch.Id))
			}
		}
	}
	if channelID != 0 && len(ids) == 0 {
		return result, ErrCPRUnmatched
	}
	now := time.Now().Unix()
	counts, err := cprOverloadCounts(ctx, ids, now)
	if err != nil {
		return result, err
	}
	result.SyncedAt = now
	for i := range channels {
		ch := &channels[i]
		acct := matched[ch.Id]
		if acct == nil {
			continue
		}
		if acct.ID == "" || acct.Enabled == nil || !slices.Contains([]string{"normal", "quota_exhausted", "error", "disabled"}, acct.Status) {
			result.Errors = append(result.Errors, fmt.Sprintf("invalid CPR account state for channel %d", ch.Id))
			continue
		}
		secrets := []string{s.key, ch.Key, strings.TrimSpace(ch.Key)}
		// Match the longest credential first if two credentials share a prefix.
		slices.SortStableFunc(secrets, func(a, b string) int { return len(b) - len(a) })
		var replacements []string
		for _, secret := range secrets {
			if secret != "" {
				replacements = append(replacements, secret, "[redacted]")
			}
		}
		redact := strings.NewReplacer(replacements...)
		t := acct.telemetry(names[acct.OutboundProxyID], now, redact)
		r := counts[ch.Id]
		t.Requests1h = r.OK + r.Overload
		t.Overload1h = r.Overload
		if t.Requests1h > 0 {
			rate := math.Round(1000*float64(r.Overload)/float64(t.Requests1h)) / 10
			t.OverloadRate1h = &rate
		}
		written, err := model.UpdateChannelCPRTelemetry(ctx, ch, t)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to store CPR telemetry for channel %d", ch.Id))
			continue
		}
		if !written {
			result.Unmatched++
			if channelID != 0 {
				return result, ErrCPRUnmatched
			}
			continue
		}
		result.Synced++
		if !s.status.AutoLinkage {
			continue
		}
		status := common.ChannelStatusAutoDisabled
		reason := "CPR account " + t.Status
		switch t.Status {
		case "normal":
			status = common.ChannelStatusEnabled
			reason = "CPR account recovered"
		case "error", "quota_exhausted", "disabled":
		default:
			continue
		}
		ch.CPRTelemetry = t
		changed, err := model.UpdateCPRChannelStatus(ch, status, reason)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("failed to link CPR channel %d status", ch.Id))
			continue
		}
		if changed {
			if status == common.ChannelStatusEnabled {
				result.AutoEnabled++
				notifyChannelEnabled(ch.Id, ch.Name)
			} else {
				result.AutoDisabled++
				notifyChannelDisabled(ch.Id, ch.Name, "", reason)
			}
		}
	}
	if len(result.Errors) > 0 {
		return result, errors.New(strings.Join(result.Errors, ", "))
	}
	return result, nil
}

// Confirm an explicit upstream quota signal with CPR before changing routing.
func refreshCPRAfterQuotaError(channelID int, errCode, errType, message string) bool {
	s := cpr
	if channelID <= 0 || !s.status.AutoLinkage || !isCPRQuotaSignal(errCode, errType, message) {
		return false
	}
	if !s.run.TryLock() {
		return false
	}
	defer s.run.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := s.sync(ctx, channelID, true)
	return err == nil && result.Synced == 1
}

func isCPRQuotaSignal(code, typ, message string) bool {
	if strings.Contains(strings.ToLower(message), "no eligible gateway account has quota") {
		return true
	}
	for _, value := range []string{code, typ} {
		switch value {
		case "quota_exhausted", "insufficient_quota", "usage_limit_reached", "account_pool_quota_exhausted":
			return true
		}
	}
	return false
}

func RunCPRTelemetrySync() {
	time.Sleep(5 * time.Second)
	ticker := time.NewTicker(time.Duration(cpr.status.IntervalSeconds) * time.Second)
	defer ticker.Stop()
	for {
		SyncCPRTelemetry(context.Background(), 0)
		<-ticker.C
	}
}
