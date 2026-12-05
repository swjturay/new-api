package controller

import (
	"errors"
	"net/http"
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
	case errors.Is(err, service.ErrInvalidInsightsFilter):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
	default:
		logger.LogError(c, common.LogText("Insights request failed: %s", err.Error()))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Internal Server Error!"))
	}
}
