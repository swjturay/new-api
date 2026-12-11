package channel

import (
	"net/http"
	"net/http/httptest"
	"testing"

	common2 "github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestApplySaltedSessionHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	// No salted context -> all session and Codex state headers untouched.
	h := http.Header{}
	h.Set("session_id", "orig-session")
	h.Set("session-id", "orig-hyphen-session")
	h.Set("conversation_id", "orig-conv")
	h.Set("conversation-id", "orig-hyphen-conv")
	h.Set("thread-id", "orig-thread")
	h.Set("x-codex-turn-state", "opaque-turn-state")
	h.Set("x-codex-turn-metadata", `{"session_id":"orig-session","turn_id":"t1"}`)
	h.Set("x-codex-window-id", "win-1")
	h.Set("x-codex-parent-thread-id", "parent-1")
	h.Set("x-codex-beta-features", "responses_websockets_v2")
	applySaltedSessionHeaders(c, h)
	assert.Equal(t, "orig-session", h.Get("session_id"))
	assert.Equal(t, "orig-hyphen-session", h.Get("session-id"))
	assert.Equal(t, "orig-conv", h.Get("conversation_id"))
	assert.Equal(t, "orig-hyphen-conv", h.Get("conversation-id"))
	assert.Equal(t, "orig-thread", h.Get("thread-id"))
	assert.Equal(t, "opaque-turn-state", h.Get("x-codex-turn-state"))
	assert.Equal(t, `{"session_id":"orig-session","turn_id":"t1"}`, h.Get("x-codex-turn-metadata"))
	assert.Equal(t, "win-1", h.Get("x-codex-window-id"))
	assert.Equal(t, "parent-1", h.Get("x-codex-parent-thread-id"))
	assert.Equal(t, "responses_websockets_v2", h.Get("x-codex-beta-features"))

	// Salted context -> all existing session headers overwritten with salted ID,
	// stale account/session-bound Codex state headers stripped, unrelated headers kept.
	salted := "11111111-2222-5333-8444-555555555555"
	common2.SetContextKey(c, appconstant.ContextKeyOpenAISessionSalted, salted)
	applySaltedSessionHeaders(c, h)
	assert.Equal(t, salted, h.Get("session_id"))
	assert.Equal(t, salted, h.Get("session-id"))
	assert.Equal(t, salted, h.Get("conversation_id"))
	assert.Equal(t, salted, h.Get("conversation-id"))
	assert.Equal(t, salted, h.Get("thread-id"))
	assert.Empty(t, h.Get("x-codex-turn-state"))
	assert.Empty(t, h.Get("x-codex-turn-metadata"))
	assert.Empty(t, h.Get("x-codex-window-id"))
	assert.Empty(t, h.Get("x-codex-parent-thread-id"))
	assert.Equal(t, "responses_websockets_v2", h.Get("x-codex-beta-features"))

	// When no session header existed yet, sets session_id to salted ID and still strips stale Codex state.
	h2 := http.Header{}
	h2.Set("x-codex-turn-state", "stale-state")
	h2.Set("x-codex-turn-metadata", `{"session_id":"old"}`)
	applySaltedSessionHeaders(c, h2)
	assert.Equal(t, salted, h2.Get("session_id"))
	assert.Empty(t, h2.Get("x-codex-turn-state"))
	assert.Empty(t, h2.Get("x-codex-turn-metadata"))
}
