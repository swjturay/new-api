package controller

import (
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func usageAmounts(s model.TokenUsageTotals) gin.H {
	cost := float64(s.GrossQuota) / common.QuotaPerUnit
	return gin.H{
		"requests":      s.Requests,
		"input_tokens":  s.InputTokens,
		"output_tokens": s.OutputTokens,
		"total_tokens":  s.InputTokens + s.OutputTokens,
		"cost":          cost, "actual_cost": float64(s.NetQuota) / common.QuotaPerUnit,
	}
}

func CompatibleUsage(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	days, err := strconv.Atoi(c.DefaultQuery("days", "7"))
	invalid := func(key string, args ...map[string]any) {
		c.JSON(http.StatusBadRequest, gin.H{"type": "error", "error": gin.H{"type": "invalid_request_error", "message": i18n.T(c, key, args...)}})
	}
	if err != nil || days < 1 || days > 90 {
		invalid(i18n.MsgUsageInvalidDays)
		return
	}
	location, err := time.LoadLocation(c.Query("timezone"))
	if err != nil {
		location = time.UTC
	}
	now := time.Now().In(location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	end, err := time.ParseInLocation(time.DateOnly, c.DefaultQuery("end_date", today.AddDate(0, 0, 1).Format(time.DateOnly)), location)
	if err != nil {
		invalid(i18n.MsgUsageInvalidDate, map[string]any{"Field": "end_date"})
		return
	}
	start, err := time.ParseInLocation(time.DateOnly, c.DefaultQuery("start_date", end.AddDate(0, 0, -30).Format(time.DateOnly)), location)
	if err != nil {
		invalid(i18n.MsgUsageInvalidDate, map[string]any{"Field": "start_date"})
		return
	}
	if !start.Before(end) {
		invalid(i18n.MsgUsageInvalidDateRange)
		return
	}
	token, ok := common.GetContextKeyType[*model.Token](c, constant.ContextKeyReadOnlyToken)
	if !ok || token == nil {
		c.Status(http.StatusUnauthorized)
		return
	}
	status := "disabled"
	valid := token.Status == common.TokenStatusEnabled || token.Status == common.TokenStatusExpired || token.Status == common.TokenStatusExhausted
	if valid {
		switch {
		case token.Status == common.TokenStatusExpired || (token.ExpiredTime != -1 && token.ExpiredTime < now.Unix()):
			status = "expired"
		case token.Status == common.TokenStatusExhausted || (!token.UnlimitedQuota && token.RemainQuota <= 0):
			status = "quota_exhausted"
		default:
			status = "active"
		}
	}
	data := gin.H{"isValid": valid, "status": status, "unit": "USD"}
	if token.UnlimitedQuota {
		data["mode"] = "unrestricted"
		plan := token.Group
		if plan == "" {
			plan = "unlimited"
		}
		data["planName"] = plan
		if token.AllowUserQuotaQuery {
			wallet, err := model.GetUserQuota(token.UserId, false)
			if err != nil {
				c.Status(http.StatusInternalServerError)
				return
			}
			balance := float64(wallet) / common.QuotaPerUnit
			data["balance"], data["remaining"] = balance, balance
		}
	} else {
		data["mode"] = "quota_limited"
		remaining := float64(max(0, token.RemainQuota)) / common.QuotaPerUnit
		data["remaining"] = remaining
		data["quota"] = gin.H{
			"unit":      "USD",
			"remaining": remaining,
			"used":      float64(token.UsedQuota) / common.QuotaPerUnit,
			"limit":     (float64(token.UsedQuota) + float64(token.RemainQuota)) / common.QuotaPerUnit,
		}
	}
	if token.ExpiredTime != -1 {
		data["expires_at"] = time.Unix(token.ExpiredTime, 0).UTC().Format(time.RFC3339)
		data["days_until_expiry"] = max(int64(0), token.ExpiredTime-now.Unix()) / 86400
	}
	firstDay := today.AddDate(0, 0, 1-days)
	total, daily, models, err := model.TokenUsageStats(c.Request.Context(), token, firstDay, now, start, end, days)
	if err != nil {
		data["stats_available"] = false
		c.JSON(http.StatusOK, data)
		return
	}
	todayUsage := model.TokenUsageTotals{}
	dailyUsage := make([]gin.H, 0, len(daily))
	for _, row := range daily {
		amounts := usageAmounts(row.TokenUsageTotals)
		amounts["date"] = firstDay.AddDate(0, 0, row.Day).Format(time.DateOnly)
		dailyUsage = append(dailyUsage, amounts)
		if row.Day == days-1 {
			todayUsage = row.TokenUsageTotals
		}
	}
	modelStats := make([]gin.H, 0, len(models))
	for _, row := range models {
		amounts := usageAmounts(row.TokenUsageTotals)
		amounts["model"] = row.ModelName
		modelStats = append(modelStats, amounts)
	}
	data["usage"] = gin.H{"today": usageAmounts(todayUsage), "total": usageAmounts(total)}
	data["daily_usage"] = dailyUsage
	data["model_stats"] = modelStats
	c.JSON(http.StatusOK, data)
}
