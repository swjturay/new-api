package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Rejections exit before distribution, upstream retry, and billing.
func UserConcurrencyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := common.GetContextKeyInt(c, constant.ContextKeyUserId)
		waitStart := time.Now()
		release, err := service.AcquireUserSlot(c.Request.Context(), userID, common.GetContextKeyInt(c, constant.ContextKeyUserMaxConcurrency), c.GetString(common.RequestIdKey))
		if errors.Is(err, service.ErrUserConcurrencyExceeded) {
			c.Header("Retry-After", "3")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "user_concurrency_limit_exceeded", "message": i18n.T(c, i18n.MsgUserConcurrencyExceeded)}})
			return
		}
		if errors.Is(err, service.ErrUserConcurrencyQueueTimeout) {
			c.Header("Retry-After", "5")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "user_concurrency_queue_timeout", "message": i18n.T(c, i18n.MsgUserConcurrencyQueueTimeout)}})
			return
		}
		if errors.Is(err, service.ErrUserConcurrencyServerShuttingDown) {
			c.Header("Retry-After", "1")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "server_error", "code": "server_shutting_down", "message": i18n.T(c, i18n.MsgServerShuttingDown)}})
			return
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			c.AbortWithStatus(499)
			return
		}
		if err != nil {
			common.SysError(err.Error())
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "server_error", "message": i18n.T(c, i18n.MsgUserConcurrencyUnavailable)}})
			return
		}
		if waited := time.Since(waitStart); waited >= 50*time.Millisecond {
			logger.LogInfo(c, common.LogText("user concurrency queue acquired: user=%d wait=%dms", userID, waited.Milliseconds()))
		}
		defer release()
		c.Next()
	}
}
