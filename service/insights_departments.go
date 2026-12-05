package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
)

const (
	insightsUnassigned   = "__unassigned__"
	insightsMinDate      = "2020-01-01"
	insightsMaxRangeDays = 1100
)

var ErrInvalidInsightsFilter = errors.New("invalid insights filter")

type InsightsFilter struct {
	From, To, Granularity string
	Departments, Models   []string
}

type insightsDateRange struct {
	from, to, through time.Time
	granularity       string
}

func insightsDay(t time.Time) time.Time {
	y, m, d := t.In(insightsLocation).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, insightsLocation)
}

func (f InsightsFilter) dateRange(now time.Time) (insightsDateRange, error) {
	today := insightsDay(now)
	if f.From == "" {
		f.From = "2026-07-01"
	}
	if f.To == "" {
		f.To = today.Format(time.DateOnly)
	}
	if f.Granularity == "" {
		f.Granularity = "month"
	}
	if !slices.Contains([]string{"day", "week", "month"}, f.Granularity) {
		return insightsDateRange{}, ErrInvalidInsightsFilter
	}
	from, fromErr := time.ParseInLocation(time.DateOnly, f.From, insightsLocation)
	to, toErr := time.ParseInLocation(time.DateOnly, f.To, insightsLocation)
	if fromErr != nil || toErr != nil || from.Format(time.DateOnly) != f.From || to.Format(time.DateOnly) != f.To ||
		from.After(to) || f.From < insightsMinDate || to.After(from.AddDate(0, 0, insightsMaxRangeDays-1)) {
		return insightsDateRange{}, ErrInvalidInsightsFilter
	}
	through := to
	if today.Before(through) {
		through = today
	}
	return insightsDateRange{from: from, to: to, through: through, granularity: f.Granularity}, nil
}

func (r insightsDateRange) naturalDays() int64 {
	return max((r.through.Unix()-r.from.Unix())/86400+1, 0)
}

func insightsMonthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, insightsLocation)
}

func (r insightsDateRange) buckets() []string {
	buckets := make([]string, 0)
	if r.naturalDays() == 0 {
		return buckets
	}
	switch r.granularity {
	case "day":
		for d := r.from; !d.After(r.through); d = d.AddDate(0, 0, 1) {
			buckets = append(buckets, d.Format(time.DateOnly))
		}
	case "week":
		monday := r.from.AddDate(0, 0, -(int(r.from.Weekday())+6)%7)
		for d := monday; !d.After(r.through); d = d.AddDate(0, 0, 7) {
			buckets = append(buckets, d.Format(time.DateOnly))
		}
	case "month":
		for d := insightsMonthStart(r.from); !d.After(r.through); d = d.AddDate(0, 1, 0) {
			buckets = append(buckets, d.Format("2006-01"))
		}
	}
	return buckets
}

type insightsMember struct {
	Id          int
	Username    string
	DisplayName string
	Department  string
	CreatedAt   int64
}

func (m insightsMember) name() string {
	if strings.TrimSpace(m.DisplayName) == "" {
		return m.Username
	}
	return m.DisplayName
}

func insightsMembers(ctx context.Context) ([]insightsMember, error) {
	var members []insightsMember
	err := model.DB.WithContext(ctx).Model(&model.User{}).
		Select("id", "username", "display_name", "department", "created_at").Find(&members).Error
	for i := range members {
		department := strings.TrimSpace(members[i].Department)
		if department == "" {
			department = insightsUnassigned
		}
		members[i].Department = department
	}
	return members, err
}

func insightsDepartmentLabel(id string) string {
	if id == insightsUnassigned {
		return "未分配"
	}
	return id
}

type insightsArchiveCoverage struct {
	StartDate         string `json:"start_date"`
	EndDate           string `json:"end_date"`
	HasSub2APIArchive bool   `json:"has_sub2api_archive"`
}

func insightsCoverage(ctx context.Context) (insightsArchiveCoverage, error) {
	var sources []struct {
		Source, StartDate, EndDate string
	}
	err := model.DB.WithContext(ctx).Model(&model.InsightsUserModelDaily{}).
		Select("source, MIN(stat_date) AS start_date, MAX(stat_date) AS end_date").
		Where("source IN ?", []string{model.InsightsSourceNewAPI, model.InsightsSourceSub2API}).
		Group("source").Scan(&sources).Error
	var coverage insightsArchiveCoverage
	for _, source := range sources {
		if coverage.StartDate == "" || source.StartDate < coverage.StartDate {
			coverage.StartDate = source.StartDate
		}
		coverage.EndDate = max(coverage.EndDate, source.EndDate)
		coverage.HasSub2APIArchive = coverage.HasSub2APIArchive || source.Source == model.InsightsSourceSub2API
	}
	return coverage, err
}

type insightsOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type insightsModel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

type InsightsBootstrap struct {
	Timezone        string                  `json:"timezone"`
	GeneratedAt     string                  `json:"generated_at"`
	Today           string                  `json:"today"`
	CanViewInsights bool                    `json:"can_view_insights"`
	IsAdmin         bool                    `json:"is_admin"`
	Departments     []insightsOption        `json:"departments"`
	Models          []insightsModel         `json:"models"`
	Coverage        insightsArchiveCoverage `json:"coverage"`
}

func GetInsightsBootstrap(ctx context.Context, isAdmin bool) (InsightsBootstrap, error) {
	now := time.Now()
	result := InsightsBootstrap{
		Timezone: insightsTimezone, GeneratedAt: now.In(insightsLocation).Format(time.RFC3339), Today: insightsDay(now).Format(time.DateOnly),
		CanViewInsights: true, IsAdmin: isAdmin, Departments: []insightsOption{}, Models: []insightsModel{},
	}
	members, err := insightsMembers(ctx)
	if err != nil {
		return result, err
	}
	departments := make(map[string]bool)
	for _, member := range members {
		id := member.Department
		if !departments[id] {
			result.Departments = append(result.Departments, insightsOption{Value: id, Label: insightsDepartmentLabel(id)})
			departments[id] = true
		}
	}
	slices.SortFunc(result.Departments, func(a, b insightsOption) int { return cmp.Compare(a.Value, b.Value) })

	var models []model.InsightsUserModelDaily
	err = model.DB.WithContext(ctx).Model(&model.InsightsUserModelDaily{}).
		Distinct("model_name", "platform").Where("source IN ?", []string{model.InsightsSourceNewAPI, model.InsightsSourceSub2API}).
		Order("model_name, platform").Find(&models).Error
	if err != nil {
		return result, err
	}
	platforms := make(map[string]string)
	for _, row := range models {
		platforms[row.ModelName] = insightsModelPlatform(row.ModelName, platforms[row.ModelName], row.Platform)
	}
	for name, platform := range platforms {
		result.Models = append(result.Models, insightsModel{ID: name, Name: name, Platform: platform})
	}
	slices.SortFunc(result.Models, func(a, b insightsModel) int { return cmp.Compare(a.ID, b.ID) })
	result.Coverage, err = insightsCoverage(ctx)
	return result, err
}

// Use one platform per model ID when the archive and live rollup disagree.
func insightsModelPlatform(name, current, candidate string) string {
	if candidate == "" || candidate == "unknown" {
		candidate = insightsPlatform(name)
	}
	if current == "" || current == "unknown" || (candidate != "unknown" && candidate < current) {
		return candidate
	}
	return current
}

type insightsUsage struct {
	TotalTokens, InputTokens, OutputTokens, CacheReads, Requests int64
}

func (u *insightsUsage) add(row model.InsightsUserModelDaily) {
	input := row.InputTokens + row.CacheCreationTokens + row.CacheReadTokens
	u.InputTokens += input
	u.OutputTokens += row.OutputTokens
	u.TotalTokens += input + row.OutputTokens
	u.CacheReads += row.CacheReadTokens
	u.Requests += row.UsageCount
}

func insightsRatio(numerator, denominator int64) *float64 {
	if denominator == 0 {
		return nil
	}
	ratio := float64(numerator) / float64(denominator)
	return &ratio
}

// Visit once per daily user/model/source row. Department and member presence
// come from the same live user snapshot as the membership totals.
func visitInsightsUsage(ctx context.Context, dates insightsDateRange, members map[int]insightsMember, visit func(model.InsightsUserModelDaily, insightsMember)) error {
	if dates.naturalDays() == 0 || len(members) == 0 {
		return nil
	}
	db := model.DB.WithContext(ctx).Model(&model.InsightsUserModelDaily{})
	rows, err := db.Where("source IN ? AND stat_date BETWEEN ? AND ?",
		[]string{model.InsightsSourceNewAPI, model.InsightsSourceSub2API},
		dates.from.Format(time.DateOnly), dates.through.Format(time.DateOnly)).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row model.InsightsUserModelDaily
		if err := db.ScanRows(rows, &row); err != nil {
			return err
		}
		if member, ok := members[row.UserId]; ok && len(row.StatDate) == len(time.DateOnly) {
			visit(row, member)
		}
	}
	return rows.Err()
}

func insightsSelected(values []string, value string) bool {
	return len(values) == 0 || slices.Contains(values, value)
}

type insightsSummary struct {
	TotalMembers         int64    `json:"total_members"`
	ActiveMembers        int64    `json:"active_members"`
	RequestCount         int64    `json:"request_count"`
	TotalTokens          int64    `json:"total_tokens"`
	DailyAvgTokens       *float64 `json:"daily_avg_tokens"`
	DailyPerCapitaTokens *float64 `json:"daily_per_capita_tokens"`
	OutputTokens         int64    `json:"output_tokens"`
	OutputTokenRatio     *float64 `json:"output_token_ratio"`
	CacheHitRate         *float64 `json:"cache_hit_rate"`
	NaturalDays          int64    `json:"natural_days"`
}

type insightsMemberDistribution struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type insightsGrowth struct {
	Bucket string `json:"bucket"`
	Users  int64  `json:"users"`
}

type insightsDepartmentTokens struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	TotalTokens int64  `json:"total_tokens"`
}

type insightsSeriesPoint struct {
	Bucket       string                     `json:"bucket"`
	TotalTokens  int64                      `json:"total_tokens"`
	OutputTokens int64                      `json:"output_tokens"`
	CacheHitRate *float64                   `json:"cache_hit_rate"`
	Departments  []insightsDepartmentTokens `json:"departments"`
}

type insightsRangeCoverage struct {
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
}

type InsightsDepartmentOverview struct {
	Summary            insightsSummary              `json:"summary"`
	MemberDistribution []insightsMemberDistribution `json:"member_distribution"`
	UserGrowth         []insightsGrowth             `json:"user_growth"`
	Series             []insightsSeriesPoint        `json:"series"`
	Coverage           insightsRangeCoverage        `json:"coverage"`
}

func GetDepartmentOverview(ctx context.Context, filter InsightsFilter) (InsightsDepartmentOverview, error) {
	return getDepartmentOverview(ctx, filter, time.Now())
}

func getDepartmentOverview(ctx context.Context, filter InsightsFilter, now time.Time) (InsightsDepartmentOverview, error) {
	result := InsightsDepartmentOverview{
		MemberDistribution: []insightsMemberDistribution{}, UserGrowth: []insightsGrowth{}, Series: []insightsSeriesPoint{},
	}
	dates, err := filter.dateRange(now)
	if err != nil {
		return result, err
	}
	members, err := insightsMembers(ctx)
	if err != nil {
		return result, err
	}
	distribution := make(map[string]int64)
	selectedMembers := make(map[int]insightsMember)
	createdAt := make([]int64, 0, len(members))
	for _, member := range members {
		distribution[member.Department]++
		createdAt = append(createdAt, member.CreatedAt)
		if insightsSelected(filter.Departments, member.Department) {
			selectedMembers[member.Id] = member
		}
	}
	for id, count := range distribution {
		result.MemberDistribution = append(result.MemberDistribution, insightsMemberDistribution{ID: id, Name: insightsDepartmentLabel(id), Count: count})
	}
	slices.SortFunc(result.MemberDistribution, func(a, b insightsMemberDistribution) int { return cmp.Compare(a.ID, b.ID) })
	slices.Sort(createdAt)
	var current int
	for month := insightsMonthStart(dates.from); !month.After(dates.to); month = month.AddDate(0, 1, 0) {
		end := month.AddDate(0, 1, 0).Unix()
		for current < len(createdAt) && createdAt[current] < end {
			current++
		}
		result.UserGrowth = append(result.UserGrowth, insightsGrowth{Bucket: month.Format("2006-01"), Users: int64(current)})
	}

	active := make(map[int]bool)
	var total insightsUsage
	type bucketUsage struct {
		insightsUsage
		departments map[string]int64
	}
	buckets := make(map[string]*bucketUsage)
	err = visitInsightsUsage(ctx, dates, selectedMembers, func(row model.InsightsUserModelDaily, member insightsMember) {
		if !insightsSelected(filter.Models, row.ModelName) {
			return
		}
		total.add(row)
		if row.UsageCount > 0 {
			active[member.Id] = true
		}
		key := row.StatDate
		switch dates.granularity {
		case "month":
			key = key[:7]
		case "week":
			day, _ := time.ParseInLocation(time.DateOnly, key, insightsLocation)
			key = day.AddDate(0, 0, -(int(day.Weekday())+6)%7).Format(time.DateOnly)
		}
		bucket := buckets[key]
		if bucket == nil {
			bucket = &bucketUsage{departments: make(map[string]int64)}
			buckets[key] = bucket
		}
		bucket.add(row)
		bucket.departments[member.Department] += row.InputTokens + row.CacheCreationTokens + row.CacheReadTokens + row.OutputTokens
	})
	if err != nil {
		return result, err
	}
	for _, key := range dates.buckets() {
		point := insightsSeriesPoint{Bucket: key, Departments: []insightsDepartmentTokens{}}
		if bucket := buckets[key]; bucket != nil {
			point.TotalTokens, point.OutputTokens = bucket.TotalTokens, bucket.OutputTokens
			point.CacheHitRate = insightsRatio(bucket.CacheReads, bucket.InputTokens)
			for id, tokens := range bucket.departments {
				point.Departments = append(point.Departments, insightsDepartmentTokens{ID: id, Name: insightsDepartmentLabel(id), TotalTokens: tokens})
			}
			slices.SortFunc(point.Departments, func(a, b insightsDepartmentTokens) int { return cmp.Compare(a.ID, b.ID) })
		}
		result.Series = append(result.Series, point)
	}
	days, memberCount := dates.naturalDays(), int64(len(selectedMembers))
	result.Summary = insightsSummary{
		TotalMembers: memberCount, ActiveMembers: int64(len(active)), RequestCount: total.Requests,
		TotalTokens: total.TotalTokens, OutputTokens: total.OutputTokens, NaturalDays: days,
		DailyAvgTokens: insightsRatio(total.TotalTokens, days), DailyPerCapitaTokens: insightsRatio(total.TotalTokens, days*memberCount),
		OutputTokenRatio: insightsRatio(total.OutputTokens, total.TotalTokens), CacheHitRate: insightsRatio(total.CacheReads, total.InputTokens),
	}
	coverage, err := insightsCoverage(ctx)
	result.Coverage = insightsRangeCoverage{StartDate: coverage.StartDate, EndDate: coverage.EndDate}
	switch {
	case days == 0 || coverage.StartDate == "" || coverage.StartDate > dates.through.Format(time.DateOnly) || coverage.EndDate < dates.from.Format(time.DateOnly):
		result.Coverage.Status, result.Coverage.Detail = "empty", "No data available"
	case coverage.StartDate > dates.from.Format(time.DateOnly) || coverage.EndDate < dates.through.Format(time.DateOnly):
		result.Coverage.Status = "partial"
	default:
		result.Coverage.Status, result.Coverage.Detail = "complete", ""
	}
	return result, err
}

type insightsParetoEntry[ID int | string] struct {
	ID              ID      `json:"id"`
	Name            string  `json:"name"`
	Tokens          int64   `json:"tokens"`
	Ratio           float64 `json:"ratio"`
	CumulativeRatio float64 `json:"cumulative_ratio"`
}

type insightsMemberPareto struct {
	insightsParetoEntry[int]
	Department string `json:"department"`
}

type insightsMemberTokens struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Department  string `json:"department"`
	TotalTokens int64  `json:"total_tokens"`
}

type insightsMonthlyMembers struct {
	Bucket  string                 `json:"bucket"`
	Members []insightsMemberTokens `json:"members"`
}

type insightsModelTokens struct {
	ModelID     string `json:"model_id"`
	Name        string `json:"name"`
	Platform    string `json:"platform"`
	TotalTokens int64  `json:"total_tokens"`
	UsageCount  int64  `json:"usage_count"`
}

type insightsModelSeriesPoint struct {
	Bucket string                `json:"bucket"`
	Models []insightsModelTokens `json:"models"`
}

type insightsPerformance struct {
	TPM           *float64 `json:"tpm"`
	RPM           *float64 `json:"rpm"`
	TTFTMs        *float64 `json:"ttft_ms"`
	TTFTSamples   int64    `json:"ttft_samples"`
	TPOTMs        *float64 `json:"tpot_ms"`
	TPOTSamples   int64    `json:"tpot_samples"`
	WindowMinutes int64    `json:"window_minutes"`
}

type InsightsDepartmentDetails struct {
	DepartmentPareto  []insightsParetoEntry[string] `json:"department_pareto"`
	MemberPareto      []insightsMemberPareto        `json:"member_pareto"`
	MonthlyMembers    []insightsMonthlyMembers      `json:"monthly_members"`
	ModelSeries       []insightsModelSeriesPoint    `json:"model_series"`
	Performance       insightsPerformance           `json:"performance"`
	MonthlyActualCost []MonthlyActualCostPoint      `json:"monthly_actual_cost"`
}

type MonthlyActualCostPoint struct {
	Month        string      `json:"month"`
	ActualCost   *float64    `json:"actual_cost"`
	PlatformCost json.Number `json:"platform_cost"`
	Completeness float64     `json:"completeness"`
}

func GetDepartmentDetails(ctx context.Context, filter InsightsFilter, performanceModel string) (InsightsDepartmentDetails, error) {
	return getDepartmentDetails(ctx, filter, performanceModel, time.Now())
}

func getDepartmentDetails(ctx context.Context, filter InsightsFilter, performanceModel string, now time.Time) (InsightsDepartmentDetails, error) {
	result := InsightsDepartmentDetails{
		DepartmentPareto: []insightsParetoEntry[string]{}, MemberPareto: []insightsMemberPareto{},
		MonthlyMembers: []insightsMonthlyMembers{}, ModelSeries: []insightsModelSeriesPoint{}, MonthlyActualCost: []MonthlyActualCostPoint{},
	}
	dates, err := filter.dateRange(now)
	if err != nil {
		return result, err
	}
	members, err := insightsMembers(ctx)
	if err != nil {
		return result, err
	}
	selectedMembers := make(map[int]insightsMember)
	for _, member := range members {
		if insightsSelected(filter.Departments, member.Department) {
			selectedMembers[member.Id] = member
		}
	}
	departmentTokens := make(map[string]int64)
	memberTokens := make(map[int]int64)
	type monthlyUsage struct {
		members map[int]int64
		models  map[string]insightsModelTokens
	}
	months := make(map[string]*monthlyUsage)
	var total, requests, perfTokens, ttft, ttftSamples, tpotSamples int64
	var tpot float64
	err = visitInsightsUsage(ctx, dates, selectedMembers, func(row model.InsightsUserModelDaily, member insightsMember) {
		tokens := row.InputTokens + row.CacheCreationTokens + row.CacheReadTokens + row.OutputTokens
		if performanceModel == "" || performanceModel == row.ModelName {
			requests += row.UsageCount
			perfTokens += tokens
			ttft += row.FirstTokenSumMs
			ttftSamples += row.FirstTokenSamples
			tpot += row.TpotSumMs
			tpotSamples += row.TpotSamples
		}
		if !insightsSelected(filter.Models, row.ModelName) {
			return
		}
		total += tokens
		departmentTokens[member.Department] += tokens
		memberTokens[member.Id] += tokens
		month := row.StatDate[:7]
		usage := months[month]
		if usage == nil {
			usage = &monthlyUsage{members: make(map[int]int64), models: make(map[string]insightsModelTokens)}
			months[month] = usage
		}
		usage.members[member.Id] += tokens
		key := row.ModelName
		m := usage.models[key]
		m.ModelID, m.Name = key, key
		m.Platform = insightsModelPlatform(key, m.Platform, row.Platform)
		m.TotalTokens += tokens
		m.UsageCount += row.UsageCount
		usage.models[key] = m
	})
	if err != nil {
		return result, err
	}
	result.DepartmentPareto = insightsPareto(departmentTokens, total, insightsDepartmentLabel)
	for _, entry := range insightsPareto(memberTokens, total, func(id int) string { return selectedMembers[id].name() }) {
		result.MemberPareto = append(result.MemberPareto, insightsMemberPareto{insightsParetoEntry: entry, Department: insightsDepartmentLabel(selectedMembers[entry.ID].Department)})
	}
	for month := insightsMonthStart(dates.from); !month.After(dates.through); month = month.AddDate(0, 1, 0) {
		key := month.Format("2006-01")
		memberPoint := insightsMonthlyMembers{Bucket: key, Members: []insightsMemberTokens{}}
		modelPoint := insightsModelSeriesPoint{Bucket: key, Models: []insightsModelTokens{}}
		if usage := months[key]; usage != nil {
			for id, tokens := range usage.members {
				member := selectedMembers[id]
				memberPoint.Members = append(memberPoint.Members, insightsMemberTokens{ID: id, Name: member.name(), Department: insightsDepartmentLabel(member.Department), TotalTokens: tokens})
			}
			slices.SortFunc(memberPoint.Members, func(a, b insightsMemberTokens) int {
				return cmp.Or(cmp.Compare(b.TotalTokens, a.TotalTokens), cmp.Compare(a.ID, b.ID))
			})
			memberPoint.Members = memberPoint.Members[:min(15, len(memberPoint.Members))]
			for _, item := range usage.models {
				modelPoint.Models = append(modelPoint.Models, item)
			}
			slices.SortFunc(modelPoint.Models, func(a, b insightsModelTokens) int { return cmp.Compare(a.ModelID, b.ModelID) })
		}
		result.MonthlyMembers = append(result.MonthlyMembers, memberPoint)
		result.ModelSeries = append(result.ModelSeries, modelPoint)
	}
	minutes := dates.naturalDays() * 24 * 60
	result.Performance = insightsPerformance{
		TPM: insightsRatio(perfTokens, minutes), RPM: insightsRatio(requests, minutes), WindowMinutes: minutes,
		TTFTMs: insightsRatio(ttft, ttftSamples), TTFTSamples: ttftSamples, TPOTSamples: tpotSamples,
	}
	if tpotSamples > 0 {
		average := tpot / float64(tpotSamples)
		result.Performance.TPOTMs = &average
	}
	current := now.In(insightsLocation).Format(insightsCostMonthLayout)
	if current >= insightsCostFirstMonth {
		data, err := loadCostData(ctx, current)
		if err != nil {
			return result, err
		}
		usage, err := loadCostUsage(ctx, insightsCostFirstMonth, current, false)
		if err != nil {
			return result, err
		}
		first, _ := parseCostMonth(insightsCostFirstMonth, now)
		for _, point := range data.trend(usage, first, insightsMonthStart(now.In(insightsLocation)), filter.Departments, "") {
			var completeness float64
			if point.TotalAccounts > 0 {
				completeness = float64(point.CompletedAccounts) / float64(point.TotalAccounts)
			}
			var actualCost *float64
			if point.CompletedAccounts > 0 {
				amount, _ := strconv.ParseFloat(point.ActualCost, 64)
				actualCost = &amount
			}
			result.MonthlyActualCost = append(result.MonthlyActualCost, MonthlyActualCostPoint{
				Month: point.Month, ActualCost: actualCost, PlatformCost: json.Number(point.PlatformCost), Completeness: completeness,
			})
		}
	}
	return result, nil
}

func insightsPareto[ID int | string](counts map[ID]int64, total int64, name func(ID) string) []insightsParetoEntry[ID] {
	entries := make([]insightsParetoEntry[ID], 0, len(counts))
	for id, tokens := range counts {
		if tokens > 0 {
			entries = append(entries, insightsParetoEntry[ID]{ID: id, Name: name(id), Tokens: tokens})
		}
	}
	slices.SortFunc(entries, func(a, b insightsParetoEntry[ID]) int {
		return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.ID, b.ID))
	})
	var cumulative int64
	for i := range entries {
		cumulative += entries[i].Tokens
		entries[i].Ratio = float64(entries[i].Tokens) / float64(total)
		entries[i].CumulativeRatio = float64(cumulative) / float64(total)
	}
	return entries
}
