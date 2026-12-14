package controller

import (
	"compress/gzip"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const (
	otelInternalTokenEnv    = "OTEL_INTERNAL_TOKEN"
	otelInternalTokenHeader = "X-Otel-Internal-Token"
	otelMaxIngestBodyBytes  = 10 << 20 // 10 MiB
)

// OtelInternalAuthMiddleware guards cluster-internal OTel endpoints with a
// shared secret configured via OTEL_INTERNAL_TOKEN. Fails closed when unset.
func OtelInternalAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		expected := strings.TrimSpace(os.Getenv(otelInternalTokenEnv))
		if expected == "" {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"success": false,
				"message": "otel internal ingest is not configured",
			})
			return
		}
		provided := strings.TrimSpace(c.GetHeader(otelInternalTokenHeader))
		if len(provided) != len(expected) || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "unauthorized",
			})
			return
		}
		c.Next()
	}
}

// ResolveOtelToken validates an employee's existing New API sk-... token on
// behalf of otel-auth-sidecar and returns authoritative user & group identity.
func ResolveOtelToken(c *gin.Context) {
	rawToken := strings.TrimSpace(c.GetHeader("X-Client-Token"))
	if rawToken == "" {
		rawToken = strings.TrimSpace(c.GetHeader("Authorization"))
	}
	if rawToken == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": "missing client token",
		})
		return
	}
	identity, err := service.ResolveOtelClientToken(rawToken)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": "invalid token",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    identity,
	})
}

// IngestOtelLogs accepts OTLP-HTTP JSON logs batches from otel-collector-contrib.
func IngestOtelLogs(c *gin.Context) {
	var reader io.Reader = c.Request.Body
	if strings.EqualFold(strings.TrimSpace(c.GetHeader("Content-Encoding")), "gzip") {
		gz, err := gzip.NewReader(c.Request.Body)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"message": "invalid gzip request body",
			})
			return
		}
		defer gz.Close()
		reader = gz
	}
	body, err := io.ReadAll(io.LimitReader(reader, otelMaxIngestBodyBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "failed to read request body",
		})
		return
	}
	if len(body) > otelMaxIngestBodyBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{
			"success": false,
			"message": "payload exceeds 10MiB limit",
		})
		return
	}
	var payload service.OtlpExportLogsRequest
	if err := json.Unmarshal(body, &payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid OTLP JSON payload",
		})
		return
	}
	summary := service.IngestOtelLogs(&payload)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    summary,
	})
}
