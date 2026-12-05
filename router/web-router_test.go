package router

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWebFallbackServesSetupScripts(t *testing.T) {
	dir := t.TempDir()
	script, err := os.ReadFile("../web/public/scripts/aigw-setup.sh")
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(filepath.Join(dir, "scripts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scripts", "aigw-setup.sh"), script, 0o644))

	const index = "<html>dashboard</html>"
	engine := gin.New()
	engine.NoRoute(frontendFallback(static.LocalFile(dir, false), []byte(index), func(c *gin.Context) { c.Next() })...)

	existing := httptest.NewRecorder()
	engine.ServeHTTP(existing, httptest.NewRequest(http.MethodGet, "/scripts/aigw-setup.sh?version=2026.12.06", nil))
	require.Equal(t, http.StatusOK, existing.Code)
	assert.Equal(t, "no-cache", existing.Header().Get("Cache-Control"))
	assert.Equal(t, script, existing.Body.Bytes())

	missing := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/scripts/missing.py", nil)
	request.Header.Set("Accept", "text/html")
	engine.ServeHTTP(missing, request)
	require.Equal(t, http.StatusNotFound, missing.Code)
	assert.Contains(t, missing.Header().Get("Content-Type"), "application/json")
	assert.NotContains(t, missing.Body.String(), index)
}
