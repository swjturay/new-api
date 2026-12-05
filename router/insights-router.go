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
	insights.POST("/admin/rollup", middleware.AdminAuth(), controller.RollupInsights)
}
