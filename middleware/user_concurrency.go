package middleware

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Rejections exit before distribution, upstream retry, and billing.
func UserConcurrencyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		release, err := service.AcquireUserSlot(c.Request.Context(), common.GetContextKeyInt(c, constant.ContextKeyUserId), common.GetContextKeyInt(c, constant.ContextKeyUserMaxConcurrency), c.GetString(common.RequestIdKey))
		if errors.Is(err, service.ErrUserConcurrencyExceeded) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "user_concurrency_limit_exceeded", "message": i18n.T(c, i18n.MsgUserConcurrencyExceeded)}})
			return
		}
		if err != nil {
			common.SysError(err.Error())
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "server_error", "message": i18n.T(c, i18n.MsgUserConcurrencyUnavailable)}})
			return
		}
		defer release()
		c.Next()
	}
}
