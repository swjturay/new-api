package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPassThroughBodySessionOverloadSalting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("OPENAI_SESSION_OVERLOAD_ROTATE_THRESHOLD", "2")
	t.Setenv("OPENAI_SESSION_OVERLOAD_FAILURE_WINDOW_SECONDS", "180")
	t.Setenv("OPENAI_SESSION_OVERLOAD_EPOCH_TTL_SECONDS", "1800")

	rawSeed := "019d748f-790a-7270-bbbe-pass-through-1"
	rawBody := []byte(`{"model":"gpt-5.4","prompt_cache_key":"` + rawSeed + `","input":"hi"}`)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{},
		RelayFormat: types.RelayFormatOpenAIResponses,
		TokenId:     777,
	}
	info.ChannelOtherSettings.AllowServiceTier = true

	newCtx := func() *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.Header.Set("session_id", rawSeed)
		return c
	}

	storage, err := common.CreateBodyStorage(rawBody)
	require.NoError(t, err)
	defer storage.Close()

	// Attempt 1 (healthy epoch=0): body untouched.
	c1 := newCtx()
	body1, closer1, apiErr := passThroughBody(c1, info, storage)
	require.Nil(t, apiErr)
	out1, err := io.ReadAll(body1)
	require.NoError(t, err)
	_ = closer1.Close()
	assert.Equal(t, rawSeed, ojson.GetBytes(out1, "prompt_cache_key").String())
	assert.Equal(t, "", common.GetContextKeyString(c1, constant.ContextKeyOpenAISessionSalted))

	// Trigger 2 consecutive overload failures on this session.
	service.RecordSessionOverloadFailure(c1)
	service.RecordSessionOverloadFailure(c1)

	// Attempt 2 (epoch=1): prompt_cache_key rewritten & salted header context populated.
	c2 := newCtx()
	body2, closer2, apiErr := passThroughBody(c2, info, storage)
	require.Nil(t, apiErr)
	out2, err := io.ReadAll(body2)
	require.NoError(t, err)
	_ = closer2.Close()

	expectedSalted := service.DeriveEpochSessionID(rawSeed, 1)
	assert.Equal(t, expectedSalted, ojson.GetBytes(out2, "prompt_cache_key").String())
	assert.Equal(t, expectedSalted, common.GetContextKeyString(c2, constant.ContextKeyOpenAISessionSalted))

	// Stateful continuation with previous_response_id must NEVER be mutated even at epoch=1.
	statefulBody := []byte(`{"model":"gpt-5.4","previous_response_id":"resp_abc","prompt_cache_key":"` + rawSeed + `","input":"follow up"}`)
	statefulStorage, err := common.CreateBodyStorage(statefulBody)
	require.NoError(t, err)
	defer statefulStorage.Close()

	c3 := newCtx()
	body3, closer3, apiErr := passThroughBody(c3, info, statefulStorage)
	require.Nil(t, apiErr)
	out3, err := io.ReadAll(body3)
	require.NoError(t, err)
	_ = closer3.Close()
	assert.Equal(t, rawSeed, ojson.GetBytes(out3, "prompt_cache_key").String())
	assert.Equal(t, "", common.GetContextKeyString(c3, constant.ContextKeyOpenAISessionSalted))
}
