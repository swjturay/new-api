package router

import (
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

func SetRelayRouter(router *gin.Engine, frontend ...gin.HandlerFunc) {
	router.Use(middleware.CORS())
	router.Use(middleware.DecompressRequestMiddleware())
	router.Use(middleware.BodyStorageCleanup()) // 清理请求体存储
	router.Use(middleware.StatsMiddleware())
	usage := gin.HandlersChain{middleware.RouteTag("relay"), middleware.CriticalRateLimit(), middleware.TokenAuthReadOnly(), controller.CompatibleUsage}
	router.GET("/v1/usage", usage...)
	registerDashboardAlias(router, "/usage", "/v1/usage", frontend, usage)
	// https://platform.openai.com/docs/api-reference/introduction
	modelAuth := gin.HandlersChain{middleware.RouteTag("relay"), middleware.TokenAuth()}
	registerRelayRoute(router, http.MethodGet, "/v1/models", append(modelAuth, listRelayModels), "/backend-api/codex/models")
	registerDashboardAlias(router, "/models", "/v1/models", frontend, append(modelAuth, listRelayModels))
	registerRelayRoute(router, http.MethodGet, "/v1/models/:model", append(modelAuth, retrieveRelayModel))
	registerDashboardAlias(router, "/models/:model", "/v1/models/:model", frontend, append(modelAuth, retrieveRelayModel))

	geminiRouter := router.Group("/v1beta/models")
	geminiRouter.Use(middleware.RouteTag("relay"))
	geminiRouter.Use(middleware.TokenAuth())
	{
		geminiRouter.GET("", func(c *gin.Context) {
			controller.ListModels(c, constant.ChannelTypeGemini)
		})
	}

	geminiCompatibleRouter := router.Group("/v1beta/openai/models")
	geminiCompatibleRouter.Use(middleware.RouteTag("relay"))
	geminiCompatibleRouter.Use(middleware.TokenAuth())
	{
		geminiCompatibleRouter.GET("", func(c *gin.Context) {
			controller.ListModels(c, constant.ChannelTypeOpenAI)
		})
	}

	playgroundRouter := router.Group("/pg")
	playgroundRouter.Use(middleware.RouteTag("relay"))
	playgroundRouter.Use(middleware.SystemPerformanceCheck())
	playgroundRouter.Use(middleware.UserAuth(), middleware.UserConcurrencyLimit(), middleware.Distribute())
	{
		playgroundRouter.POST("/chat/completions", controller.Playground)
	}
	relayAuth := gin.HandlersChain{middleware.RouteTag("relay"), middleware.SystemPerformanceCheck(), middleware.TokenAuth()}
	// WebSocket events apply their own limiter after the handshake.
	registerRelayRoute(router, http.MethodGet, "/v1/responses", append(relayAuth, controller.ResponsesWebSocket), "/responses", "/backend-api/codex/responses")
	limited := slices.Concat(relayAuth, gin.HandlersChain{middleware.ModelRequestRateLimit()})
	registerRelayRoute(router, http.MethodPost, "/v1/messages/count_tokens", append(limited, controller.CountClaudeTokens), "/messages/count_tokens")
	limited = slices.Concat(limited, gin.HandlersChain{middleware.UserConcurrencyLimit()})
	distributed := slices.Concat(limited, gin.HandlersChain{middleware.Distribute()})
	registerRelayRoute(router, http.MethodPost, "/v1/messages", append(distributed, relayFormat(types.RelayFormatClaude)), "/messages")
	registerRelayRoute(router, http.MethodPost, "/v1/chat/completions", append(distributed, relayFormat(types.RelayFormatOpenAI)), "/chat/completions")
	registerRelayRoute(router, http.MethodPost, "/v1/responses/compact", append(distributed, relayFormat(types.RelayFormatOpenAIResponsesCompaction)), "/responses/compact", "/backend-api/codex/responses/compact")
	registerRelayRoute(router, http.MethodPost, "/v1/alpha/search", append(distributed, relayFormat(types.RelayFormatOpenAIAlphaSearch)), "/alpha/search", "/backend-api/codex/alpha/search")

	relayV1Router := router.Group("/v1", limited...)
	{
		// WebSocket 路由（统一到 Relay）
		wsRouter := relayV1Router.Group("")
		wsRouter.Use(middleware.Distribute())
		wsRouter.GET("/realtime", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatOpenAIRealtime)
		})
	}
	{
		//http router
		httpRouter := relayV1Router.Group("")
		httpRouter.Use(middleware.Distribute())

		httpRouter.POST("/completions", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatOpenAI)
		})
		// DeepSeek Search and Fetch API routes
		httpRouter.POST("/tools/search", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatDeepSeekTools)
		})
		httpRouter.POST("/tools/fetch", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatDeepSeekTools)
		})

		// image related routes. /images/generations and /images/edits are
		// host protocol endpoints (openai_image) registered by
		// SetTaskPluginProtocolRouter; unclaimed models fall back to Relay.
		httpRouter.POST("/edits", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatOpenAIImage)
		})

		// embedding related routes
		httpRouter.POST("/embeddings", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatEmbedding)
		})

		// audio related routes
		httpRouter.POST("/audio/transcriptions", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatOpenAIAudio)
		})
		httpRouter.POST("/audio/translations", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatOpenAIAudio)
		})
		httpRouter.POST("/audio/speech", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatOpenAIAudio)
		})

		// rerank related routes
		httpRouter.POST("/rerank", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatRerank)
		})

		// gemini relay routes
		httpRouter.POST("/engines/:model/embeddings", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatGemini)
		})
		httpRouter.POST("/models/*path", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatGemini)
		})

		// other relay routes
		httpRouter.POST("/moderations", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatOpenAI)
		})

		// not implemented
		httpRouter.POST("/images/variations", controller.RelayNotImplemented)
		httpRouter.GET("/files", controller.RelayNotImplemented)
		httpRouter.POST("/files", controller.RelayNotImplemented)
		httpRouter.DELETE("/files/:id", controller.RelayNotImplemented)
		httpRouter.GET("/files/:id/content", controller.RelayNotImplemented)
		httpRouter.POST("/fine-tunes", controller.RelayNotImplemented)
		httpRouter.GET("/fine-tunes", controller.RelayNotImplemented)
		httpRouter.GET("/fine-tunes/:id", controller.RelayNotImplemented)
		httpRouter.POST("/fine-tunes/:id/cancel", controller.RelayNotImplemented)
		httpRouter.GET("/fine-tunes/:id/events", controller.RelayNotImplemented)
		httpRouter.DELETE("/models/:model", controller.RelayNotImplemented)
	}

	relayMjRouter := router.Group("/mj")
	relayMjRouter.Use(middleware.RouteTag("relay"))
	relayMjRouter.Use(middleware.SystemPerformanceCheck())
	registerMjRouterGroup(relayMjRouter)

	relayMjModeRouter := router.Group("/:mode/mj")
	relayMjModeRouter.Use(middleware.RouteTag("relay"))
	relayMjModeRouter.Use(middleware.SystemPerformanceCheck())
	registerMjRouterGroup(relayMjModeRouter)
	//relayMjRouter.Use()

	relayGeminiRouter := router.Group("/v1beta")
	// :countTokens is not implemented. Answer it like an unregistered route
	// before auth/channel selection instead of silently relaying it as
	// generateContent (#7283).
	relayGeminiRouter.Use(func(c *gin.Context) {
		if strings.HasSuffix(c.Request.URL.Path, ":countTokens") {
			controller.RelayNotFound(c)
			c.Abort()
		}
	})
	// Veo's :predictLongRunning goes to the plugin route that declares it (the
	// google plugin's POST /v1beta/models/:model) before this group's auth,
	// rate limit and channel selection; without one it stays with the relay.
	relayGeminiRouter.Use(func(c *gin.Context) {
		if strings.HasSuffix(c.Request.URL.Path, ":predictLongRunning") {
			defaultPluginDispatcher.dispatch(c)
		}
	})
	relayGeminiRouter.Use(middleware.RouteTag("relay"))
	relayGeminiRouter.Use(middleware.SystemPerformanceCheck())
	relayGeminiRouter.Use(middleware.TokenAuth())
	relayGeminiRouter.Use(middleware.ModelRequestRateLimit())
	relayGeminiRouter.Use(middleware.UserConcurrencyLimit(), middleware.Distribute())
	{
		// Gemini API 路径格式: /v1beta/models/{model_name}:{action}
		relayGeminiRouter.POST("/models/*path", func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatGemini)
		})
	}
}

func registerMjRouterGroup(relayMjRouter *gin.RouterGroup) {
	relayMjRouter.GET("/image/:id", relay.RelayMidjourneyImage)
	relayMjRouter.Use(middleware.TokenAuth())
	relayMjRouter.GET("/task/:id/fetch", middleware.Distribute(), controller.RelayMidjourney)
	relayMjRouter.GET("/task/:id/image-seed", middleware.Distribute(), controller.RelayMidjourney)
	relayMjRouter.POST("/task/list-by-condition", middleware.Distribute(), controller.RelayMidjourney)
	relayMjRouter.Use(middleware.UserConcurrencyLimit(), middleware.Distribute())
	{
		relayMjRouter.POST("/submit/action", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/shorten", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/modal", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/imagine", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/change", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/simple-change", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/describe", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/blend", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/edits", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/video", controller.RelayMidjourney)
		//relayMjRouter.POST("/notify", controller.RelayMidjourney)
		relayMjRouter.POST("/insight-face/swap", controller.RelayMidjourney)
		relayMjRouter.POST("/submit/upload-discord-images", controller.RelayMidjourney)
	}
}

func registerRelayRoute(router *gin.Engine, method, canonical string, handlers gin.HandlersChain, aliases ...string) {
	router.Handle(method, canonical, handlers...)
	for _, alias := range aliases {
		router.Group("", middleware.CanonicalRelayPath(canonical)).Handle(method, alias, handlers...)
	}
}

func relayFormat(format types.RelayFormat) gin.HandlerFunc {
	return func(c *gin.Context) { controller.Relay(c, format) }
}

func listRelayModels(c *gin.Context) {
	switch {
	case c.GetHeader("x-api-key") != "" && c.GetHeader("anthropic-version") != "":
		controller.ListModels(c, constant.ChannelTypeAnthropic)
	case c.GetHeader("x-goog-api-key") != "" || c.Query("key") != "":
		controller.ListModels(c, constant.ChannelTypeGemini)
	default:
		controller.ListModels(c, constant.ChannelTypeOpenAI)
	}
}

func retrieveRelayModel(c *gin.Context) {
	if c.GetHeader("x-api-key") != "" && c.GetHeader("anthropic-version") != "" {
		controller.RetrieveModel(c, constant.ChannelTypeAnthropic)
		return
	}
	controller.RetrieveModel(c, constant.ChannelTypeOpenAI)
}

// A browser navigation runs the ordinary frontend middleware on the original
// path. API requests enter the canonical relay chain with the Gin parameters intact.
func registerDashboardAlias(router *gin.Engine, alias, canonical string, frontend, api gin.HandlersChain) {
	handlers := gin.HandlersChain{func(c *gin.Context) {
		c.Writer.Header().Add("Vary", "Accept, Authorization, x-api-key, x-goog-api-key")
		headers := c.Request.Header
		hasCredential := len(headers.Values("Authorization")) > 0 || len(headers.Values("x-api-key")) > 0
		query := c.Request.URL.Query()
		modelClient := alias != "/usage" && (len(headers.Values("x-goog-api-key")) > 0 || query.Has("key") || query.Has("client_version"))
		if !hasCredential && !modelClient && prefersDashboardPage(headers.Get("Accept")) {
			c.Set("dashboard_navigation", true)
		}
	}}
	for _, h := range frontend {
		handlers = append(handlers, func(c *gin.Context) {
			if c.GetBool("dashboard_navigation") {
				h(c)
			}
		})
	}
	handlers = append(handlers, func(c *gin.Context) {
		if c.GetBool("dashboard_navigation") {
			if len(frontend) == 0 {
				c.Status(http.StatusNotFound)
			}
			c.Abort()
		}
	}, middleware.CanonicalRelayPath(canonical))
	router.GET(alias, append(handlers, api...)...)
}
