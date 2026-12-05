package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func GetCPRStatus(c *gin.Context) { common.ApiSuccess(c, service.GetCPRStatus()) }
func SyncCPR(c *gin.Context) {
	id := 0
	if raw := c.Param("id"); raw != "" {
		var err error
		id, err = strconv.Atoi(raw)
		if err != nil || id <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, errors.New("invalid channel ID"))
			return
		}
	}
	result, err := service.SyncCPRTelemetry(c.Request.Context(), id)
	if id == 0 && (err == nil || result.Synced > 0 && len(result.Errors) > 0) {
		common.ApiSuccess(c, result)
		return
	}
	if err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, service.ErrCPRNotConfigured):
			status = http.StatusBadRequest
		case errors.Is(err, service.ErrCPRUnmatched), errors.Is(err, gorm.ErrRecordNotFound):
			status = http.StatusNotFound
		}
		common.ApiErrorStatus(c, status, err, gin.H{"data": result})
		return
	}
	ch, err := model.GetChannelById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"channel_id": id, "status": ch.Status, "cpr_telemetry": ch.GetCPRTelemetry(), "balance_detail": ch.GetBalanceDetail()})
}
