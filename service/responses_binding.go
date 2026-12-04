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
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/hot"
)

const responsesBindingTTL = 6 * time.Hour

const responsesBindingNamespace = "new-api:responses_binding:v1"

var localResponseBindings = sync.OnceValue(func() *cachex.HybridCache[model.ResponseBinding] {
	return cachex.NewHybridCache(cachex.HybridCacheConfig[model.ResponseBinding]{
		Namespace: responsesBindingNamespace,
		Memory: func() *hot.HotCache[string, model.ResponseBinding] {
			return hot.NewHotCache[string, model.ResponseBinding](hot.LRU, 100_000).WithTTL(responsesBindingTTL).WithJanitor().Build()
		},
	})
})

func responsesBindings() *cachex.HybridCache[model.ResponseBinding] {
	if !common.RedisEnabled || common.RDB == nil {
		return localResponseBindings()
	}
	return cachex.NewHybridCache(cachex.HybridCacheConfig[model.ResponseBinding]{
		Namespace: responsesBindingNamespace, Redis: common.RDB, RedisCodec: cachex.JSONCodec[model.ResponseBinding]{},
	})
}

// A typed field uses the same JSON decoding rules as the relay DTO, including
// escaped field names. Reject two spellings so passthrough and decoded requests
// cannot disagree about the object whose ownership was checked.
type continuationID struct {
	value string
	seen  bool
}

var ErrDuplicatePreviousResponseID = errors.New("previous_response_id must be provided once")

func ContinuationValidationError(c *gin.Context, err error) error {
	if errors.Is(err, ErrDuplicatePreviousResponseID) {
		return errors.New(i18n.T(c, i18n.MsgRelayDuplicatePreviousResponseID))
	}
	return err
}

func (id *continuationID) UnmarshalJSON(data []byte) error {
	if id.seen {
		return ErrDuplicatePreviousResponseID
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

func RecordResponsesBinding(c *gin.Context, id string) *types.NewAPIError {
	if strings.TrimSpace(id) == "" || !IsHTTPResponses(c) || c.GetInt("id") <= 0 || c.GetInt("channel_id") <= 0 {
		return nil
	}
	key := responsesBindingKey(id)
	now := time.Now()
	binding := model.ResponseBinding{
		ResponseID:     key,
		ChannelID:      c.GetInt("channel_id"),
		UserID:         c.GetInt("id"),
		TokenID:        c.GetInt("token_id"),
		CreatedAt:      now.Unix(),
		ExpiresAt:      now.Add(responsesBindingTTL).Unix(),
		KeyFingerprint: model.ResponseKeyFingerprint(common.GetContextKeyString(c, constant.ContextKeyChannelKey)),
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 2*time.Second)
	defer cancel()
	// A live entry from the cache-only deployment may predate this table.
	cache := responsesBindings()
	cached, found, err := cache.Get(key)
	if err != nil {
		return bindingUnavailable(c)
	}
	if found && cached.UserID != binding.UserID {
		return bindingUnavailable(c)
	}
	stored, err := binding.Save(ctx)
	if err != nil {
		common.SysError(common.LogText("failed to store Responses channel binding: %v", err))
		// A cache-only entry must be reconciled with the durable owner before use.
		binding.ExpiresAt = 0
		if found {
			err = cache.SetWithTTL(key, binding, responsesBindingTTL)
		} else {
			cacheCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 2*time.Second)
			defer cancel()
			err = cache.SetIfAbsentWithTTL(cacheCtx, key, binding, responsesBindingTTL)
		}
	} else {
		err = cache.SetWithTTL(key, stored, responsesBindingTTL)
	}
	if err != nil {
		common.SysError(common.LogText("failed to cache Responses channel binding: %v", err))
	}
	if stored.UserID != 0 && stored.UserID != binding.UserID {
		return bindingUnavailable(c)
	}
	return nil
}

func bindingUnavailable(c *gin.Context) *types.NewAPIError {
	return types.NewOpenAIError(errors.New(i18n.T(c, i18n.MsgRelayResponseBindingUnavailable)), types.ErrorCodeBadResponse, http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
}

// ResolveResponsesBinding runs before routing, even for a token-pinned request.
// A cache error cannot be treated as a miss when checking ownership.
func ResolveResponsesBinding(c *gin.Context, previousID string) *ChannelSelectError {
	previousID = strings.TrimSpace(previousID)
	common.SetContextKey(c, constant.ContextKeyPreviousResponseID, previousID)
	common.SetContextKey(c, constant.ContextKeyResponsesBoundChannel, 0)
	common.SetContextKey(c, constant.ContextKeyResponsesBoundKey, "")
	if previousID == "" {
		return nil
	}
	key := responsesBindingKey(previousID)
	cache := responsesBindings()
	binding, found, cacheErr := cache.Get(key)
	if found && binding.ExpiresAt == 0 {
		binding.ResponseID = key
		binding.ExpiresAt = binding.CreatedAt + int64(responsesBindingTTL/time.Second)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 2*time.Second)
		defer cancel()
		var err error
		binding, err = binding.Save(ctx)
		if err != nil {
			return &ChannelSelectError{StatusCode: http.StatusServiceUnavailable, MessageID: i18n.MsgRelayResponseBindingUnavailable}
		}
		if ttl := time.Until(time.Unix(binding.ExpiresAt, 0)); ttl > 0 {
			_ = cache.SetWithTTL(key, binding, ttl)
		}
	}
	if !found {
		var err error
		binding, found, err = model.FindResponseBinding(c.Request.Context(), key)
		if err != nil || (!found && cacheErr != nil) {
			return &ChannelSelectError{StatusCode: http.StatusServiceUnavailable, MessageID: i18n.MsgRelayResponseBindingUnavailable}
		}
		if ttl := time.Until(time.Unix(binding.ExpiresAt, 0)); found && ttl > 0 && cacheErr == nil {
			_ = cache.SetWithTTL(key, binding, ttl)
		}
	}

	if found {
		if binding.UserID <= 0 || binding.UserID != c.GetInt("id") {
			return &ChannelSelectError{StatusCode: http.StatusNotFound, MessageID: i18n.MsgRelayResponseNotFound}
		}
		common.SetContextKey(c, constant.ContextKeyResponsesBoundChannel, binding.ChannelID)
		common.SetContextKey(c, constant.ContextKeyResponsesBoundKey, binding.KeyFingerprint)
	}
	return nil
}
