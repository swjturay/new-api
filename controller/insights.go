package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func GetInsightsBootstrap(c *gin.Context) {
	result, err := service.GetInsightsBootstrap(c.Request.Context(), c.GetInt("role") >= common.RoleAdminUser)
	writeInsightsResponse(c, result, err)
}

func GetDepartmentOverview(c *gin.Context) {
	result, err := service.GetDepartmentOverview(c.Request.Context(), insightsFilter(c))
	writeInsightsResponse(c, result, err)
}

func GetDepartmentDetails(c *gin.Context) {
	result, err := service.GetDepartmentDetails(c.Request.Context(), insightsFilter(c), c.Query("performance_model"))
	writeInsightsResponse(c, result, err)
}

func GetInsightsCosts(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))
	result, err := service.GetCostDashboard(c.Request.Context(), service.CostFilter{
		Month: c.Query("month"), Department: c.Query("department"), Platform: c.Query("platform"),
		Search: c.Query("q"), Contributor: c.Query("contributor"), Payment: c.Query("payment_method"),
		Status: c.Query("status"), Completeness: c.Query("completeness"), Registration: c.Query("registration"),
		Page: page, PageSize: pageSize,
	})
	writeInsightsResponse(c, result, err)
}

func SaveInsightsCostAccountMonth(c *gin.Context) {
	accountKey, month, ok := strings.Cut(strings.TrimPrefix(c.Param("account_path"), "/"), "/months/")
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	var input service.SaveCostAccountMonthInput
	if err := c.ShouldBindJSON(&input); err != nil {
		writeInsightsResponse(c, nil, service.ErrInvalidInsightsFilter)
		return
	}
	input.AccountKey, input.Month, input.ActorUserID = accountKey, month, c.GetInt("id")
	err := service.SaveCostAccountMonth(c.Request.Context(), input)
	if err == nil {
		recordManageAudit(c, "insights.cost_month_save", map[string]any{
			"account_key": input.AccountKey, "month": input.Month, "contributor_user_id": input.ContributorUserID,
		})
	}
	writeInsightsResponse(c, nil, err)
}

func StopInsightsCostAccount(c *gin.Context) {
	accountKey, ok := strings.CutSuffix(strings.TrimPrefix(c.Param("account_path"), "/"), "/stop")
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	var input struct {
		Month string `json:"month"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		writeInsightsResponse(c, nil, service.ErrInvalidInsightsFilter)
		return
	}
	err := service.StopCostAccountAfterMonth(c.Request.Context(), accountKey, input.Month, c.GetInt("id"))
	if err == nil {
		recordManageAudit(c, "insights.cost_account_stop", map[string]any{"account_key": accountKey, "month": input.Month})
	}
	writeInsightsResponse(c, nil, err)
}

func RollupInsights(c *gin.Context) {
	writeInsightsResponse(c, nil, service.RollupInsights(c.Request.Context()))
}

func insightsFilter(c *gin.Context) service.InsightsFilter {
	return service.InsightsFilter{
		From: c.Query("from"), To: c.Query("to"), Granularity: c.Query("granularity"),
		Departments: insightsQueryList(c.QueryArray("departments")), Models: insightsQueryList(c.QueryArray("models")),
	}
}

func insightsQueryList(values []string) []string {
	var result []string
	for _, value := range values {
		if item := strings.TrimSpace(value); item != "" {
			result = append(result, item)
		}
	}
	return result
}

func writeInsightsResponse(c *gin.Context, data any, err error) {
	switch {
	case err == nil:
		common.ApiSuccess(c, data)
	case errors.Is(err, service.ErrCostStopConflict):
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("Conflict"))
	case errors.Is(err, service.ErrCostAccountNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Content not found."))
	case errors.Is(err, service.ErrInvalidInsightsFilter), errors.Is(err, service.ErrCostContributorNotFound), errors.Is(err, service.ErrCostDeletedAccount):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
	default:
		logger.LogError(c, common.LogText("Insights request failed: %s", err.Error()))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Internal Server Error!"))
	}
}
