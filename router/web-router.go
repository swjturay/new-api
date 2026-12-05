package router

import (
	"embed"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-contrib/gzip"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
)

// WebAssets holds the embedded dashboard frontend assets.
type WebAssets struct {
	BuildFS   embed.FS
	IndexPage []byte
}

func webFallback(assets WebAssets, pluginDispatcher gin.HandlerFunc) gin.HandlersChain {
	return frontendFallback(common.EmbedFolder(assets.BuildFS, "web/dist"), assets.IndexPage, pluginDispatcher)
}

func frontendFallback(frontendFS static.ServeFileSystem, indexPage []byte, pluginDispatcher gin.HandlerFunc) gin.HandlersChain {
	compress := gzip.Gzip(gzip.DefaultCompression)

	return gin.HandlersChain{
		pluginDispatcher,
		middleware.RouteTag("web"),
		func(c *gin.Context) {
			// ServeFrontendFiles sends build files already compressed.
			if !frontendFS.Exists("/", c.Request.URL.Path) {
				compress(c)
			}
		},
		middleware.AccessTokenAudit(),
		middleware.GlobalWebRateLimit(frontendFS),
		middleware.Cache(),
		middleware.ServeFrontendFiles(frontendFS),
		func(c *gin.Context) {
			if strings.HasPrefix(c.Request.RequestURI, "/v1") || strings.HasPrefix(c.Request.RequestURI, "/api") ||
				strings.HasPrefix(c.Request.RequestURI, "/assets") || strings.HasPrefix(c.Request.URL.Path, "/scripts/") {
				controller.RelayNotFound(c)
				return
			}
			c.Header("Cache-Control", "no-cache")
			c.Data(http.StatusOK, "text/html; charset=utf-8", indexPage)
		},
	}
}

// A wildcard from a CLI is enough to accept JSON. Browsers explicitly
// advertise HTML, sometimes alongside other representations.
func prefersDashboardPage(accept string) bool {
	var htmlQuality, jsonQuality float64
	for item := range strings.SplitSeq(accept, ",") {
		media, params, err := mime.ParseMediaType(strings.TrimSpace(item))
		if err != nil {
			continue
		}
		quality := 1.0
		if q, ok := params["q"]; ok {
			quality, err = strconv.ParseFloat(q, 64)
			if err != nil || quality < 0 || quality > 1 {
				continue
			}
		}
		switch media {
		case "text/html":
			htmlQuality = max(htmlQuality, quality)
		case "application/json":
			jsonQuality = max(jsonQuality, quality)
		}
	}
	return htmlQuality > 0 && htmlQuality >= jsonQuality
}
