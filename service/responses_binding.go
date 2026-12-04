package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
)

const responsesBindingTTL = 6 * time.Hour

type ResponsesBinding struct {
	ChannelID int   `json:"channel_id"`
	UserID    int   `json:"user_id"`
	TokenID   int   `json:"token_id"`
	CreatedAt int64 `json:"created_at"`
}

var responsesBindings = sync.OnceValue(func() *cachex.HybridCache[ResponsesBinding] {
	return cachex.NewHybridCache(cachex.HybridCacheConfig[ResponsesBinding]{
		Namespace:    "new-api:responses_binding:v1",
		Redis:        common.RDB,
		RedisEnabled: func() bool { return common.RedisEnabled },
		RedisCodec:   cachex.JSONCodec[ResponsesBinding]{},
		Memory: func() *hot.HotCache[string, ResponsesBinding] {
			return hot.NewHotCache[string, ResponsesBinding](hot.LRU, 100_000).WithTTL(responsesBindingTTL).WithJanitor().Build()
		},
	})
})

// A typed field uses the same JSON decoding rules as the relay DTO, including
// escaped field names. Reject two spellings so passthrough and decoded requests
// cannot disagree about the object whose ownership was checked.
type continuationID struct {
	value string
	seen  bool
}

func (id *continuationID) UnmarshalJSON(data []byte) error {
	if id.seen {
		return errors.New("previous_response_id must be provided once")
	}
	id.seen = true
	return common.Unmarshal(data, &id.value)
}

func ReadResponsesContinuation(body common.ReplayableBody) (string, error) {
	if body.Size() == 0 {
		return "", nil
	}
	var request struct {
		Previous continuationID `json:"previous_response_id"`
	}
	if storage, ok := body.(common.BodyStorage); ok && !storage.IsDisk() {
		data, err := storage.Bytes()
		if err != nil {
			return "", err
		}
		err = common.UnmarshalNoCopy(data, &request)
		return strings.TrimSpace(request.Previous.value), err
	}
	reader, err := body.NewReader()
	if err != nil {
		return "", err
	}
	defer reader.Close()
	err = common.DecodeJsonBody(reader, &request)
	return strings.TrimSpace(request.Previous.value), err
}

func IsHTTPResponses(c *gin.Context) bool {
	if c.Request == nil || c.Request.Method != http.MethodPost {
		return false
	}
	// Compaction accepts the same previous_response_id and needs the same owner check.
	switch strings.TrimSuffix(c.Request.URL.Path, "/compact") {
	case "/v1/responses", "/responses", "/backend-api/codex/responses":
		return true
	}
	return false
}

func responsesBindingKey(id string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(id))))
}

func RecordResponsesBinding(c *gin.Context, id string) {
	if strings.TrimSpace(id) == "" || !IsHTTPResponses(c) {
		return
	}
	binding := ResponsesBinding{ChannelID: c.GetInt("channel_id"), UserID: c.GetInt("id"), TokenID: c.GetInt("token_id"), CreatedAt: time.Now().Unix()}
	if binding.UserID <= 0 || binding.ChannelID <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 2*time.Second)
	defer cancel()
	if err := responsesBindings().SetIfAbsentWithTTL(ctx, responsesBindingKey(id), binding, responsesBindingTTL); err != nil {
		common.SysError(common.LogText("failed to store Responses channel binding: %v", err))
	}
}

// ResolveResponsesBinding runs before routing, even for a token-pinned request.
// A cache error cannot be treated as a miss when checking ownership.
func ResolveResponsesBinding(c *gin.Context, previousID string) *ChannelSelectError {
	previousID = strings.TrimSpace(previousID)
	common.SetContextKey(c, constant.ContextKeyPreviousResponseID, previousID)
	common.SetContextKey(c, constant.ContextKeyResponsesBoundChannel, 0)
	if previousID == "" {
		return nil
	}
	binding, found, err := responsesBindings().Get(responsesBindingKey(previousID))
	if err != nil {
		return &ChannelSelectError{StatusCode: http.StatusServiceUnavailable, MessageID: i18n.MsgRelayResponseBindingUnavailable}
	}
	if found {
		if binding.UserID <= 0 || binding.UserID != c.GetInt("id") {
			return &ChannelSelectError{StatusCode: http.StatusNotFound, MessageID: i18n.MsgRelayResponseNotFound}
		}
		common.SetContextKey(c, constant.ContextKeyResponsesBoundChannel, binding.ChannelID)
	}
	return nil
}
