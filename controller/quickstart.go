package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/quickstart_setting"
	"github.com/gin-gonic/gin"
)

func GetQuickstartConfig(c *gin.Context) {
	common.ApiSuccess(c, quickstart_setting.GetCatalog())
}
