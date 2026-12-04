package middleware

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

// CanonicalRelayPath makes an alias transparent to path-based relay handlers.
func CanonicalRelayPath(canonical string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := common.GetContextKey(c, constant.ContextKeyOriginalRequestPath); !ok {
			common.SetContextKey(c, constant.ContextKeyOriginalRequestPath, c.Request.URL.Path)
		}
		path := canonical
		if strings.Contains(path, ":") {
			segments := strings.Split(path, "/")
			for i, segment := range segments {
				if name, ok := strings.CutPrefix(segment, ":"); ok {
					segments[i] = c.Param(name)
				}
			}
			path = strings.Join(segments, "/")
		}
		c.Request.URL.Path = path
		c.Request.URL.RawPath = ""
		c.Next()
	}
}
