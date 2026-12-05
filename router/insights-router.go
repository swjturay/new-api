package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func setInsightsRouter(api *gin.RouterGroup) {
	insights := api.Group("/insights", middleware.RouteTag(middleware.InsightsRouteTag), middleware.DisableCache(), middleware.UserAuth())
	insights.GET("/bootstrap", middleware.InsightsReadAuth(), controller.GetInsightsBootstrap)
	insights.GET("/departments/overview", middleware.InsightsReadAuth(), controller.GetDepartmentOverview)
	insights.GET("/departments/details", middleware.InsightsReadAuth(), controller.GetDepartmentDetails)
	insights.GET("/costs", middleware.InsightsReadAuth(), controller.GetInsightsCosts)
	// Capture the full path so malformed account keys containing slashes reach validation.
	insights.PUT("/admin/costs/accounts/*account_path", middleware.AdminAuth(), controller.SaveInsightsCostAccountMonth)
	insights.POST("/admin/costs/accounts/*account_path", middleware.AdminAuth(), controller.StopInsightsCostAccount)
	insights.POST("/admin/rollup", middleware.AdminAuth(), controller.RollupInsights)
}
