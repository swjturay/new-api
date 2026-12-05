package service

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
)

const (
	insightsCostMonthLayout = "2006-01"
	insightsCostFirstMonth  = "2026-06"
)

var (
	ErrCostAccountNotFound     = model.ErrCostAccountNotFound
	ErrCostContributorNotFound = model.ErrCostContributorNotFound
	ErrCostDeletedAccount      = model.ErrCostDeletedAccount
	ErrCostStopConflict        = model.ErrCostStopConflict
	costAccountKeyPattern      = regexp.MustCompile(`^(channel|sub2api):[1-9][0-9]*$`)
	costAmountPattern          = regexp.MustCompile(`^\d+(?:\.\d{1,2})?$`)
)

type CostFilter struct {
	Month, Department, Platform        string
	Search, Contributor, Payment       string
	Status, Completeness, Registration string
	Page, PageSize                     int
}

type CostContributor struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	DepartmentID string `json:"department_id"`
	Department   string `json:"department"`
	Status       int    `json:"status"`
	Deleted      bool   `json:"deleted"`
}

type CostCPRTelemetry struct {
	Status            string   `json:"status"`
	PlanTypeDisplay   string   `json:"plan_type_display"`
	WeeklyUsedPercent *float64 `json:"weekly_used_percent"`
	ProxyName         string   `json:"proxy_name"`
}

type CostAccountItem struct {
	AccountKey              string            `json:"account_key"`
	ChannelID               *int              `json:"channel_id"`
	Name                    string            `json:"name"`
	Platform                string            `json:"platform"`
	AuthType                string            `json:"auth_type"`
	Status                  string            `json:"status"`
	IsArchived              bool              `json:"is_archived"`
	DeletedMonth            string            `json:"deleted_month"`
	Registered              bool              `json:"registered"`
	Inherited               bool              `json:"inherited"`
	ConfigurationMonth      string            `json:"configuration_month"`
	Contributor             *CostContributor  `json:"contributor"`
	PaymentMethod           string            `json:"payment_method"`
	RequestCount            int64             `json:"request_count"`
	Tokens                  int64             `json:"tokens"`
	PlatformCost            string            `json:"platform_cost"`
	ActualCost              *string           `json:"actual_cost"`
	Savings                 *string           `json:"savings"`
	PreviousActualCost      *string           `json:"previous_actual_cost"`
	PreviousActualCostMonth string            `json:"previous_actual_cost_month"`
	Notes                   string            `json:"notes"`
	UpdatedBy               *CostContributor  `json:"updated_by"`
	UpdatedAt               *int64            `json:"updated_at"`
	CPRTelemetry            *CostCPRTelemetry `json:"cpr_telemetry"`
}

type CostSummary struct {
	ContributorCount  int    `json:"contributor_count"`
	AccountCount      int    `json:"account_count"`
	PlatformCost      string `json:"platform_cost"`
	ActualCost        string `json:"actual_cost"`
	Savings           string `json:"savings"`
	CompletedAccounts int    `json:"completed_accounts"`
	TotalAccounts     int    `json:"total_accounts"`
}

type CostTrendPoint struct {
	Month             string `json:"month"`
	PlatformCost      string `json:"platform_cost"`
	ActualCost        string `json:"actual_cost"`
	Savings           string `json:"savings"`
	CompletedAccounts int    `json:"completed_accounts"`
	TotalAccounts     int    `json:"total_accounts"`
}

type CostUsageDepartment struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	RequestCount int64  `json:"request_count"`
	Tokens       int64  `json:"tokens"`
	PlatformCost string `json:"platform_cost"`
}

type CostContributionDepartment struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	RequestCount int64  `json:"request_count"`
	Tokens       int64  `json:"tokens"`
	CostSummary
}

type CostDepartmentFlow struct {
	ContributionDepartmentID string `json:"contribution_department_id"`
	ContributionDepartment   string `json:"contribution_department"`
	UsageDepartmentID        string `json:"usage_department_id"`
	UsageDepartment          string `json:"usage_department"`
	PlatformCost             string `json:"platform_cost"`
}

type costOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type CostDimensions struct {
	Contributors   []CostContributor `json:"contributors"`
	Departments    []costOption      `json:"departments"`
	Platforms      []string          `json:"platforms"`
	Statuses       []string          `json:"statuses"`
	PaymentMethods []costOption      `json:"payment_methods"`
}

type CostAccountPage struct {
	Items    []CostAccountItem `json:"items"`
	Total    int               `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
	Pages    int               `json:"pages"`
}

type CostDashboard struct {
	Month                   string                       `json:"month"`
	InProgress              bool                         `json:"in_progress"`
	Summary                 CostSummary                  `json:"summary"`
	Trend                   []CostTrendPoint             `json:"trend"`
	ContributionDepartments []CostContributionDepartment `json:"contribution_departments"`
	UsageDepartments        []CostUsageDepartment        `json:"usage_departments"`
	Flows                   []CostDepartmentFlow         `json:"flows"`
	Accounts                CostAccountPage              `json:"accounts"`
	Dimensions              CostDimensions               `json:"dimensions"`
}

type SaveCostAccountMonthInput struct {
	AccountKey        string  `json:"-"`
	Month             string  `json:"-"`
	ContributorUserID int     `json:"contributor_user_id"`
	PaymentMethod     string  `json:"payment_method"`
	ActualCost        *string `json:"actual_cost"`
	Notes             string  `json:"notes"`
	ActorUserID       int     `json:"-"`
}

func parseCostMonth(month string, now time.Time) (time.Time, error) {
	parsed, err := time.ParseInLocation(insightsCostMonthLayout, month, insightsLocation)
	if err != nil || parsed.Format(insightsCostMonthLayout) != month ||
		month < insightsCostFirstMonth || month > now.In(insightsLocation).Format(insightsCostMonthLayout) {
		return time.Time{}, ErrInvalidInsightsFilter
	}
	return parsed, nil
}

func SaveCostAccountMonth(ctx context.Context, input SaveCostAccountMonthInput) error {
	if !costAccountKeyPattern.MatchString(input.AccountKey) {
		return ErrInvalidInsightsFilter
	}
	if _, err := parseCostMonth(input.Month, time.Now()); err != nil {
		return err
	}
	switch input.PaymentMethod {
	case "subscription", "payg", "other":
	default:
		return ErrInvalidInsightsFilter
	}
	var cents *int64
	if input.ActualCost != nil {
		amount := *input.ActualCost
		if !costAmountPattern.MatchString(amount) {
			return ErrInvalidInsightsFilter
		}
		dollars, fraction, _ := strings.Cut(amount, ".")
		digits := strings.TrimLeft(dollars+(fraction + "00")[:2], "0")
		value, err := strconv.ParseInt("0"+digits, 10, 64)
		if err != nil {
			return ErrInvalidInsightsFilter
		}
		cents = &value
	}
	return model.WriteInsightsCostMonth(ctx, input.Month, &model.InsightsCostAccountMonth{
		AccountKey: input.AccountKey, Month: input.Month, Registered: true, ContributorUserId: &input.ContributorUserID,
		PaymentMethod: input.PaymentMethod, ActualCostCents: cents, Notes: input.Notes, UpdatedBy: &input.ActorUserID,
	})
}

func StopCostAccountAfterMonth(ctx context.Context, accountKey, month string, actorUserID int) error {
	if !costAccountKeyPattern.MatchString(accountKey) {
		return ErrInvalidInsightsFilter
	}
	parsed, err := parseCostMonth(month, time.Now())
	if err != nil {
		return err
	}
	return model.WriteInsightsCostMonth(ctx, month, &model.InsightsCostAccountMonth{
		AccountKey: accountKey, Month: parsed.AddDate(0, 1, 0).Format(insightsCostMonthLayout), UpdatedBy: &actorUserID,
	})
}

type costAccount struct {
	model.InsightsCostAccount
	telemetry *CostCPRTelemetry
	months    []model.InsightsCostAccountMonth
}

func (a costAccount) configuration(month string) (effective, exact *model.InsightsCostAccountMonth, registered bool) {
	index, found := slices.BinarySearchFunc(a.months, month, func(row model.InsightsCostAccountMonth, key string) int {
		return cmp.Compare(row.Month, key)
	})
	if found {
		exact = &a.months[index]
	} else {
		index--
	}
	if index >= 0 {
		effective = &a.months[index]
		registered = effective.Registered && (a.DeletedMonth == "" || month <= a.DeletedMonth)
	}
	return
}

type costUsage struct {
	RequestCount int64
	Tokens       int64
	// Decimal stores the integer micro-USD value without overflowing sums.
	Micros decimal.Decimal
}

func (u *costUsage) add(other costUsage) {
	u.RequestCount += other.RequestCount
	u.Tokens += other.Tokens
	u.Micros = u.Micros.Add(other.Micros)
}

type costTotals struct {
	costUsage
	actualCents, savingsMicros decimal.Decimal
	contributors               map[int]struct{}
	total, completed           int
}

func (t *costTotals) addAccount(usage costUsage, config, exact *model.InsightsCostAccountMonth) {
	t.add(usage)
	t.total++
	if config.ContributorUserId != nil {
		if t.contributors == nil {
			t.contributors = make(map[int]struct{})
		}
		t.contributors[*config.ContributorUserId] = struct{}{}
	}
	if exact != nil && exact.ActualCostCents != nil {
		cents := decimal.NewFromInt(*exact.ActualCostCents)
		t.completed++
		t.actualCents = t.actualCents.Add(cents)
		t.savingsMicros = t.savingsMicros.Add(usage.Micros.Sub(cents.Shift(4)))
	}
}

func (t costTotals) summary() CostSummary {
	return CostSummary{
		ContributorCount: len(t.contributors), AccountCount: t.total, TotalAccounts: t.total, CompletedAccounts: t.completed,
		PlatformCost: t.Micros.Shift(-6).StringFixed(2), ActualCost: t.actualCents.Shift(-2).StringFixed(2),
		Savings: t.savingsMicros.Shift(-6).StringFixed(2),
	}
}

type costData struct {
	accounts map[string]*costAccount
	users    map[int]CostContributor
}

func loadCostData(ctx context.Context, through string) (costData, error) {
	db := model.DB.WithContext(ctx)
	data := costData{accounts: make(map[string]*costAccount), users: make(map[int]CostContributor)}
	var stored []model.InsightsCostAccount
	if err := db.Find(&stored).Error; err != nil {
		return data, err
	}
	for _, account := range stored {
		data.accounts[account.AccountKey] = &costAccount{InsightsCostAccount: account}
	}
	var channels []model.Channel
	if err := model.InsightsCostChannels(db).Find(&channels).Error; err != nil {
		return data, err
	}
	telemetryByChannel := make(map[int]*CostCPRTelemetry)
	for _, ch := range channels {
		telemetry := ch.GetCPRTelemetry()
		live := model.InsightsCostAccountForChannel(ch, telemetry != nil)
		stored := data.accounts[live.AccountKey]
		if stored != nil {
			live.DeletedMonth, live.IsArchived = stored.DeletedMonth, stored.IsArchived
			if live.IsArchived {
				live.Status = "archived"
			}
			if stored.Platform != "" {
				live.Platform = stored.Platform
			}
			if live.AuthType == "apikey" && stored.AuthType != "" && stored.AuthType != "cpr" {
				live.AuthType = stored.AuthType
			}
		}
		data.accounts[live.AccountKey] = &costAccount{InsightsCostAccount: live}
		if telemetry != nil {
			telemetryByChannel[ch.Id] = &CostCPRTelemetry{
				Status: telemetry.Status, PlanTypeDisplay: telemetry.PlanTypeDisplay,
				WeeklyUsedPercent: telemetry.WeeklyUsedPercent, ProxyName: telemetry.ProxyName,
			}
		}
	}
	for _, account := range data.accounts {
		if account.ChannelId != nil {
			account.telemetry = telemetryByChannel[*account.ChannelId]
		}
	}
	var months []model.InsightsCostAccountMonth
	if err := db.Where("month <= ?", through).Order("month").Find(&months).Error; err != nil {
		return data, err
	}
	for _, row := range months {
		if account := data.accounts[row.AccountKey]; account != nil {
			account.months = append(account.months, row)
		}
	}
	var users []model.User
	if err := db.Unscoped().Select("id", "username", "display_name", "department", "status", "deleted_at").Find(&users).Error; err != nil {
		return data, err
	}
	for _, user := range users {
		department := strings.TrimSpace(user.Department)
		if department == "" {
			department = insightsUnassigned
		}
		name := user.DisplayName
		if strings.TrimSpace(name) == "" {
			name = user.Username
		}
		data.users[user.Id] = CostContributor{
			ID: user.Id, Name: name, DepartmentID: department, Department: insightsDepartmentLabel(department),
			Status: user.Status, Deleted: user.DeletedAt.Valid,
		}
	}
	return data, nil
}

func (d costData) department(id int) string {
	if user, ok := d.users[id]; ok {
		return user.DepartmentID
	}
	return insightsUnassigned
}

func (d costData) contributionDepartment(config *model.InsightsCostAccountMonth) string {
	if config != nil && config.ContributorUserId != nil {
		return d.department(*config.ContributorUserId)
	}
	return insightsUnassigned
}

type costUsageRow struct {
	Month, AccountKey    string
	UserId               int
	RequestCount, Tokens int64
	Micros               decimal.Decimal
}

func loadCostUsage(ctx context.Context, from, to string, byUser bool) ([]costUsageRow, error) {
	query := model.DB.WithContext(ctx).Model(&model.InsightsCostMonthlyUserUsage{}).
		Where("source IN ? AND month >= ? AND month <= ?", []string{
			model.InsightsSourceNewAPI, model.InsightsSourceSub2API, model.InsightsCostSourceNewAPIMonthly,
		}, from, to).
		Group("month, account_key")
	columns := "month, account_key, SUM(request_count) AS request_count, SUM(tokens) AS tokens, SUM(platform_cost_micros) AS micros"
	if byUser {
		query = query.Group("user_id")
		columns += ", user_id"
	}
	var rows []costUsageRow
	// Individual costs are bigint. SUM's exact numeric result is scanned
	// directly into a decimal and remains in integer micro-USD until display.
	err := query.Select(columns).Scan(&rows).Error
	return rows, err
}

func (d costData) trend(rows []costUsageRow, from, to time.Time, departments []string, platform string) []CostTrendPoint {
	type monthAccount struct{ month, account string }
	usage := make(map[monthAccount]costUsage, len(rows))
	for _, row := range rows {
		usage[monthAccount{row.Month, row.AccountKey}] = costUsage{row.RequestCount, row.Tokens, row.Micros}
	}

	result := make([]CostTrendPoint, 0)
	for month := from; !month.After(to); month = month.AddDate(0, 1, 0) {
		key := month.Format(insightsCostMonthLayout)
		var totals costTotals
		for _, account := range d.accounts {
			if platform != "" && account.Platform != platform {
				continue
			}
			config, exact, registered := account.configuration(key)
			if registered && insightsSelected(departments, d.contributionDepartment(config)) {
				totals.addAccount(usage[monthAccount{key, account.AccountKey}], config, exact)
			}
		}
		summary := totals.summary()
		result = append(result, CostTrendPoint{
			Month: key, PlatformCost: summary.PlatformCost, ActualCost: summary.ActualCost, Savings: summary.Savings,
			CompletedAccounts: summary.CompletedAccounts, TotalAccounts: summary.TotalAccounts,
		})
	}
	return result
}

func (d costData) accountItem(account *costAccount, config, exact *model.InsightsCostAccountMonth, registered bool, month string, usage costUsage) CostAccountItem {
	item := CostAccountItem{
		AccountKey: account.AccountKey, ChannelID: account.ChannelId, Name: account.Name, Platform: account.Platform,
		AuthType: account.AuthType, Status: account.Status, IsArchived: account.IsArchived, DeletedMonth: account.DeletedMonth,
		Registered: registered, CPRTelemetry: account.telemetry, RequestCount: usage.RequestCount, Tokens: usage.Tokens,
		PlatformCost: usage.Micros.Shift(-6).StringFixed(2),
	}
	if config != nil {
		item.ConfigurationMonth, item.PaymentMethod = config.Month, config.PaymentMethod
		item.Inherited = registered && config.Month != month
		item.UpdatedAt = &config.UpdatedAt
		if config.UpdatedBy != nil {
			if editor, ok := d.users[*config.UpdatedBy]; ok {
				item.UpdatedBy = &editor
			}
		}
		if config.ContributorUserId != nil {
			if user, ok := d.users[*config.ContributorUserId]; ok {
				item.Contributor = &user
			}
		}
	}
	if exact != nil {
		item.Notes = exact.Notes
		if exact.ActualCostCents != nil {
			cents := decimal.NewFromInt(*exact.ActualCostCents)
			actual, savings := cents.Shift(-2).StringFixed(2), usage.Micros.Sub(cents.Shift(4)).Shift(-6).StringFixed(2)
			item.ActualCost, item.Savings = &actual, &savings
		}
	}
	for i := len(account.months) - 1; i >= 0; i-- {
		prior := account.months[i]
		if prior.Month < month && prior.ActualCostCents != nil {
			actual := decimal.NewFromInt(*prior.ActualCostCents).Shift(-2).StringFixed(2)
			item.PreviousActualCost, item.PreviousActualCostMonth = &actual, prior.Month
			break
		}
	}
	return item
}

func (f CostFilter) matchesAccount(item CostAccountItem) bool {
	if f.Search != "" && !strings.Contains(strings.ToLower(item.Name), f.Search) && !strings.Contains(item.AccountKey, f.Search) {
		return false
	}
	if f.Contributor != "" && (item.Contributor == nil ||
		!strings.Contains(strings.ToLower(item.Contributor.Name), f.Contributor) &&
			strconv.Itoa(item.Contributor.ID) != f.Contributor) {
		return false
	}
	if f.Payment != "" && item.PaymentMethod != f.Payment || f.Status != "" && item.Status != f.Status {
		return false
	}
	switch f.Completeness {
	case "completed":
		if item.ActualCost == nil {
			return false
		}
	case "missing":
		if !item.Registered || item.ActualCost != nil {
			return false
		}
	}
	return (f.Registration != "registered" || item.Registered) && (f.Registration != "unregistered" || !item.Registered)
}

func (d costData) dimensions() CostDimensions {
	result := CostDimensions{
		Contributors: []CostContributor{}, Departments: []costOption{}, Platforms: []string{}, Statuses: []string{},
		PaymentMethods: []costOption{{"subscription", "订阅"}, {"payg", "即用即付"}, {"other", "其他"}},
	}
	departments := map[string]struct{}{insightsUnassigned: {}}
	for _, user := range d.users {
		departments[user.DepartmentID] = struct{}{}
		if !user.Deleted {
			result.Contributors = append(result.Contributors, user)
		}
	}
	for id := range departments {
		result.Departments = append(result.Departments, costOption{id, insightsDepartmentLabel(id)})
	}
	slices.SortFunc(result.Contributors, func(a, b CostContributor) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(result.Departments, func(a, b costOption) int { return cmp.Compare(a.Value, b.Value) })
	for _, account := range d.accounts {
		result.Platforms = append(result.Platforms, account.Platform)
		result.Statuses = append(result.Statuses, account.Status)
	}
	slices.Sort(result.Platforms)
	slices.Sort(result.Statuses)
	result.Platforms = slices.Compact(result.Platforms)
	result.Statuses = slices.Compact(result.Statuses)
	return result
}

func GetCostDashboard(ctx context.Context, filter CostFilter) (CostDashboard, error) {
	return getCostDashboard(ctx, filter, time.Now())
}

func getCostDashboard(ctx context.Context, filter CostFilter, now time.Time) (CostDashboard, error) {
	var result CostDashboard
	current := now.In(insightsLocation).Format(insightsCostMonthLayout)
	if filter.Month == "" {
		filter.Month = current
	}
	month, err := parseCostMonth(filter.Month, now)
	if err != nil {
		return result, err
	}
	if (filter.Completeness != "" && filter.Completeness != "completed" && filter.Completeness != "missing") ||
		(filter.Registration != "" && filter.Registration != "registered" && filter.Registration != "unregistered") {
		return result, ErrInvalidInsightsFilter
	}
	filter.Search = strings.ToLower(strings.TrimSpace(filter.Search))
	filter.Contributor = strings.ToLower(strings.TrimSpace(filter.Contributor))
	data, err := loadCostData(ctx, filter.Month)
	if err != nil {
		return result, err
	}
	first, _ := parseCostMonth(insightsCostFirstMonth, now)
	start := month.AddDate(0, -11, 0)
	if start.Before(first) {
		start = first
	}
	var departments []string
	if filter.Department != "" {
		departments = []string{filter.Department}
	}
	var history []costUsageRow
	if start.Before(month) {
		history, err = loadCostUsage(ctx, start.Format(insightsCostMonthLayout), month.AddDate(0, -1, 0).Format(insightsCostMonthLayout), false)
		if err != nil {
			return result, err
		}
	}
	rows, err := loadCostUsage(ctx, filter.Month, filter.Month, true)
	if err != nil {
		return result, err
	}
	byAccount := make(map[string][]costUsageRow)
	for _, row := range rows {
		byAccount[row.AccountKey] = append(byAccount[row.AccountKey], row)
	}
	result = CostDashboard{
		Month: filter.Month, InProgress: filter.Month == current, Dimensions: data.dimensions(),
		ContributionDepartments: []CostContributionDepartment{},
		UsageDepartments:        []CostUsageDepartment{}, Flows: []CostDepartmentFlow{},
	}

	var summary costTotals
	contribution := make(map[string]*costTotals)
	usageDepartments := make(map[string]costUsage)
	type departmentPair struct{ contribution, usage string }
	flows := make(map[departmentPair]decimal.Decimal)
	items := make([]CostAccountItem, 0)
	for _, account := range data.accounts {
		config, exact, registered := account.configuration(filter.Month)
		department := data.contributionDepartment(config)
		if (filter.Platform != "" && account.Platform != filter.Platform) || !insightsSelected(departments, department) {
			continue
		}
		var usage costUsage
		for _, row := range byAccount[account.AccountKey] {
			value := costUsage{row.RequestCount, row.Tokens, row.Micros}
			usage.add(value)
			if registered {
				usageDept := data.department(row.UserId)
				total := usageDepartments[usageDept]
				total.add(value)
				usageDepartments[usageDept] = total
				key := departmentPair{department, usageDept}
				flows[key] = flows[key].Add(row.Micros)
			}
		}
		if registered {
			summary.addAccount(usage, config, exact)
			if contribution[department] == nil {
				contribution[department] = &costTotals{}
			}
			contribution[department].addAccount(usage, config, exact)
		}
		item := data.accountItem(account, config, exact, registered, filter.Month, usage)
		if filter.matchesAccount(item) {
			items = append(items, item)
		}
	}
	result.Summary = summary.summary()
	result.Trend = append(data.trend(history, start, month.AddDate(0, -1, 0), departments, filter.Platform), CostTrendPoint{
		Month: filter.Month, PlatformCost: result.Summary.PlatformCost, ActualCost: result.Summary.ActualCost, Savings: result.Summary.Savings,
		CompletedAccounts: result.Summary.CompletedAccounts, TotalAccounts: result.Summary.TotalAccounts,
	})
	for id, totals := range contribution {
		result.ContributionDepartments = append(result.ContributionDepartments, CostContributionDepartment{
			ID: id, Name: insightsDepartmentLabel(id), RequestCount: totals.RequestCount, Tokens: totals.Tokens, CostSummary: totals.summary(),
		})
	}
	for id, usage := range usageDepartments {
		result.UsageDepartments = append(result.UsageDepartments, CostUsageDepartment{
			ID: id, Name: insightsDepartmentLabel(id), RequestCount: usage.RequestCount, Tokens: usage.Tokens,
			PlatformCost: usage.Micros.Shift(-6).StringFixed(2),
		})
	}
	for pair, micros := range flows {
		result.Flows = append(result.Flows, CostDepartmentFlow{
			ContributionDepartmentID: pair.contribution, ContributionDepartment: insightsDepartmentLabel(pair.contribution),
			UsageDepartmentID: pair.usage, UsageDepartment: insightsDepartmentLabel(pair.usage), PlatformCost: micros.Shift(-6).StringFixed(2),
		})
	}
	slices.SortFunc(result.ContributionDepartments, func(a, b CostContributionDepartment) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(result.UsageDepartments, func(a, b CostUsageDepartment) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(result.Flows, func(a, b CostDepartmentFlow) int {
		return cmp.Or(cmp.Compare(a.ContributionDepartmentID, b.ContributionDepartmentID), cmp.Compare(a.UsageDepartmentID, b.UsageDepartmentID))
	})
	slices.SortFunc(items, func(a, b CostAccountItem) int {
		return cmp.Or(cmp.Compare(a.Platform, b.Platform), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.AccountKey, b.AccountKey))
	})
	pageSize := filter.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	pageSize = min(pageSize, 100)
	pages := max(1, (len(items)+pageSize-1)/pageSize)
	page := min(max(filter.Page, 1), pages)
	offset := (page - 1) * pageSize
	result.Accounts = CostAccountPage{Items: items[offset:min(offset+pageSize, len(items))], Total: len(items), Page: page, PageSize: pageSize, Pages: pages}
	return result, nil
}
