package service

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var uuidV5Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func newTestSessionContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	return c
}

func TestSessionOverloadBreakerEpochLifecycle(t *testing.T) {
	resetSessionOverloadBreakerForTest()
	t.Cleanup(resetSessionOverloadBreakerForTest)
	t.Setenv(envOpenAISessionOverloadRotateThreshold, "2")
	t.Setenv(envOpenAISessionOverloadFailureWindowSec, "180")
	t.Setenv(envOpenAISessionOverloadEpochTTLSec, "1800")

	seed := "019d748f-790a-7270-bbbe-9614a3f90b21"
	tenant := "token:42"
	c := newTestSessionContext()

	// Healthy baseline: epoch=0, untouched.
	eff, rotated := ResolveSaltedOpenAISessionID(c, tenant, seed)
	assert.False(t, rotated)
	assert.Equal(t, seed, eff)
	assert.Equal(t, "", common.GetContextKeyString(c, constant.ContextKeyOpenAISessionSalted))

	// 1st overload failure: still below threshold (2), do not bust cache yet.
	RecordSessionOverloadFailure(c)
	assert.Equal(t, 0, GetSessionOverloadEpoch(tenant, seed))
	eff, rotated = ResolveSaltedOpenAISessionID(c, tenant, seed)
	assert.False(t, rotated)
	assert.Equal(t, seed, eff)

	// 2nd consecutive overload failure: rotates to epoch=1.
	RecordSessionOverloadFailure(c)
	assert.Equal(t, 1, GetSessionOverloadEpoch(tenant, seed))
	eff1, rotated := ResolveSaltedOpenAISessionID(c, tenant, seed)
	assert.True(t, rotated)
	assert.NotEqual(t, seed, eff1)
	assert.Regexp(t, uuidV5Pattern, eff1)
	assert.Equal(t, eff1, common.GetContextKeyString(c, constant.ContextKeyOpenAISessionSalted))
	assert.Equal(t, eff1, DeriveEpochSessionID(seed, 1))

	// Success on epoch=1 keeps epoch=1 sticky and clears consecutive failure streak.
	RecordSessionOverloadSuccess(c)
	assert.Equal(t, 1, GetSessionOverloadEpoch(tenant, seed))

	// Single subsequent overload must NOT immediately jump to epoch=2.
	RecordSessionOverloadFailure(c)
	assert.Equal(t, 1, GetSessionOverloadEpoch(tenant, seed))

	// Second consecutive overload jumps to epoch=2 with a distinct deterministic UUID.
	RecordSessionOverloadFailure(c)
	assert.Equal(t, 2, GetSessionOverloadEpoch(tenant, seed))
	eff2, rotated := ResolveSaltedOpenAISessionID(c, tenant, seed)
	assert.True(t, rotated)
	assert.NotEqual(t, seed, eff2)
	assert.NotEqual(t, eff1, eff2)
	assert.Regexp(t, uuidV5Pattern, eff2)
}

func TestSessionOverloadBreakerExcludesPoolExhaustionAndStateful(t *testing.T) {
	resetSessionOverloadBreakerForTest()
	t.Cleanup(resetSessionOverloadBreakerForTest)
	t.Setenv(envOpenAISessionOverloadRotateThreshold, "2")

	// Pool exhaustion must NOT be treated as an OpenAI session black hole.
	poolErr := types.NewOpenAIError(
		assert.AnError,
		ErrorCodeAccountCapacityUnavailable,
		http.StatusServiceUnavailable,
	)
	assert.False(t, IsSessionOverloadError(poolErr))
	assert.False(t, IsUpstreamSessionOverload(types.OpenAIError{
		Type:    "service_unavailable_error",
		Code:    "account_capacity_unavailable",
		Message: "The gateway found no eligible account for this request.",
	}, http.StatusServiceUnavailable))

	// Pre-output overload & server_is_overloaded MUST match.
	c := newTestSessionContext()
	assert.True(t, IsSessionOverloadError(PreOutputOverload(c, "server overloaded")))
	assert.True(t, IsUpstreamSessionOverload(types.OpenAIError{
		Type:    "server_error",
		Code:    "server_is_overloaded",
		Message: "Our servers are currently overloaded. Please try again later.",
	}, http.StatusServiceUnavailable))

	// Stateful request with previous_response_id must NEVER record failure or rotate.
	seed := "stateful-session-seed"
	ResolveSaltedOpenAISessionID(c, "token:7", seed)
	common.SetContextKey(c, constant.ContextKeyPreviousResponseID, "resp_123")
	RecordSessionOverloadFailure(c)
	RecordSessionOverloadFailure(c)
	assert.Equal(t, 0, GetSessionOverloadEpoch("token:7", seed))

	// Bound-channel continuation must also be skipped.
	c2 := newTestSessionContext()
	ResolveSaltedOpenAISessionID(c2, "token:7", seed)
	common.SetContextKey(c2, constant.ContextKeyResponsesBoundChannel, 59)
	RecordSessionOverloadFailure(c2)
	RecordSessionOverloadFailure(c2)
	assert.Equal(t, 0, GetSessionOverloadEpoch("token:7", seed))
}

func TestSessionOverloadBreakerDisabledAndTenantIsolation(t *testing.T) {
	resetSessionOverloadBreakerForTest()
	t.Cleanup(resetSessionOverloadBreakerForTest)

	seed := "shared-client-seed"
	c1 := newTestSessionContext()
	c2 := newTestSessionContext()

	t.Setenv(envOpenAISessionOverloadRotateThreshold, "2")
	ResolveSaltedOpenAISessionID(c1, "token:100", seed)
	ResolveSaltedOpenAISessionID(c2, "token:200", seed)

	RecordSessionOverloadFailure(c1)
	RecordSessionOverloadFailure(c1)
	require.Equal(t, 1, GetSessionOverloadEpoch("token:100", seed))
	assert.Equal(t, 0, GetSessionOverloadEpoch("token:200", seed))

	// Disabling via threshold=0 immediately yields epoch=0.
	t.Setenv(envOpenAISessionOverloadRotateThreshold, "0")
	assert.Equal(t, 0, GetSessionOverloadEpoch("token:100", seed))
	eff, rotated := ResolveSaltedOpenAISessionID(c1, "token:100", seed)
	assert.False(t, rotated)
	assert.Equal(t, seed, eff)
}
