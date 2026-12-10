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

	// No salted context -> headers untouched.
	h := http.Header{}
	h.Set("session_id", "orig-session")
	h.Set("conversation_id", "orig-conv")
	applySaltedSessionHeaders(c, h)
	assert.Equal(t, "orig-session", h.Get("session_id"))
	assert.Equal(t, "orig-conv", h.Get("conversation_id"))

	// Salted context -> all existing session headers overwritten with salted ID.
	salted := "11111111-2222-5333-8444-555555555555"
	common2.SetContextKey(c, appconstant.ContextKeyOpenAISessionSalted, salted)
	applySaltedSessionHeaders(c, h)
	assert.Equal(t, salted, h.Get("session_id"))
	assert.Equal(t, salted, h.Get("conversation_id"))

	// When no session header existed yet, sets session_id to salted ID.
	h2 := http.Header{}
	applySaltedSessionHeaders(c, h2)
	assert.Equal(t, salted, h2.Get("session_id"))
}
