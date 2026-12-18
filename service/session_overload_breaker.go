package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	envOpenAISessionOverloadRotateThreshold  = "OPENAI_SESSION_OVERLOAD_ROTATE_THRESHOLD"
	envOpenAISessionOverloadFailureWindowSec = "OPENAI_SESSION_OVERLOAD_FAILURE_WINDOW_SECONDS"
	envOpenAISessionOverloadEpochTTLSec      = "OPENAI_SESSION_OVERLOAD_EPOCH_TTL_SECONDS"

	defaultOpenAISessionOverloadRotateThreshold  = 2
	defaultOpenAISessionOverloadFailureWindowSec = 180
	defaultOpenAISessionOverloadEpochTTLSec      = 1800

	sessionOverloadRedisPrefix = "newapi:sess_ov:"
	sessionOverloadMemMaxSize  = 10000
	maxSessionSeedLength       = 255
)

type sessionOverloadState struct {
	Epoch     int   `json:"epoch"`
	Failures  int   `json:"failures"`
	UpdatedAt int64 `json:"updated_at"`
}

type sessionOverloadMemEntry struct {
	state     sessionOverloadState
	expiresAt time.Time
}

var (
	sessionOverloadMu  sync.Mutex
	sessionOverloadMem = make(map[string]sessionOverloadMemEntry)
)

func sessionOverloadRotateThreshold() int {
	raw := strings.TrimSpace(os.Getenv(envOpenAISessionOverloadRotateThreshold))
	if raw == "" {
		return defaultOpenAISessionOverloadRotateThreshold
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return defaultOpenAISessionOverloadRotateThreshold
	}
	return v
}

func sessionOverloadFailureWindow() time.Duration {
	raw := strings.TrimSpace(os.Getenv(envOpenAISessionOverloadFailureWindowSec))
	if raw == "" {
		return time.Duration(defaultOpenAISessionOverloadFailureWindowSec) * time.Second
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return time.Duration(defaultOpenAISessionOverloadFailureWindowSec) * time.Second
	}
	return time.Duration(v) * time.Second
}

func sessionOverloadEpochTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv(envOpenAISessionOverloadEpochTTLSec))
	if raw == "" {
		return time.Duration(defaultOpenAISessionOverloadEpochTTLSec) * time.Second
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return time.Duration(defaultOpenAISessionOverloadEpochTTLSec) * time.Second
	}
	return time.Duration(v) * time.Second
}

// OpenAISessionTenantScope returns a stable tenant prefix for session isolation.
func OpenAISessionTenantScope(info *relaycommon.RelayInfo) string {
	if info == nil {
		return "anon"
	}
	if info.TokenId > 0 {
		return fmt.Sprintf("token:%d", info.TokenId)
	}
	if info.UserId > 0 {
		return fmt.Sprintf("user:%d", info.UserId)
	}
	return "anon"
}

// DeriveEpochSessionID derives a deterministic RFC-4122 UUIDv5-shaped session ID
// from (rawSeed, epoch). For epoch <= 0, rawSeed is returned verbatim.
func DeriveEpochSessionID(rawSeed string, epoch int) string {
	if epoch <= 0 || rawSeed == "" {
		return rawSeed
	}
	sum := sha256.Sum256([]byte("newapi-session-epoch|" + strconv.Itoa(epoch) + "|" + rawSeed))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x50 // version 5
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func sessionOverloadStorageKey(tenant, rawSeed string) string {
	sum := sha256.Sum256([]byte(tenant + "\x00" + rawSeed))
	return sessionOverloadRedisPrefix + hex.EncodeToString(sum[:12])
}

func useSessionOverloadRedis() bool {
	return common.RedisEnabled && common.RDB != nil
}

func loadSessionOverloadState(key string) (sessionOverloadState, bool) {
	if useSessionOverloadRedis() {
		raw, err := common.RedisGet(key)
		if err != nil || raw == "" {
			return sessionOverloadState{}, false
		}
		var state sessionOverloadState
		if err := json.Unmarshal([]byte(raw), &state); err != nil {
			return sessionOverloadState{}, false
		}
		return state, true
	}

	now := time.Now()
	sessionOverloadMu.Lock()
	defer sessionOverloadMu.Unlock()
	entry, ok := sessionOverloadMem[key]
	if !ok {
		return sessionOverloadState{}, false
	}
	if !now.Before(entry.expiresAt) {
		delete(sessionOverloadMem, key)
		return sessionOverloadState{}, false
	}
	return entry.state, true
}

func saveSessionOverloadState(key string, state sessionOverloadState, ttl time.Duration) {
	if ttl <= 0 {
		deleteSessionOverloadState(key)
		return
	}
	if useSessionOverloadRedis() {
		raw, err := json.Marshal(state)
		if err != nil {
			return
		}
		_ = common.RedisSet(key, string(raw), ttl)
		return
	}

	now := time.Now()
	sessionOverloadMu.Lock()
	defer sessionOverloadMu.Unlock()
	if len(sessionOverloadMem) >= sessionOverloadMemMaxSize {
		for k, entry := range sessionOverloadMem {
			if !now.Before(entry.expiresAt) {
				delete(sessionOverloadMem, k)
			}
		}
		if len(sessionOverloadMem) >= sessionOverloadMemMaxSize {
			// Evict oldest arbitrary entry to stay bounded.
			for k := range sessionOverloadMem {
				delete(sessionOverloadMem, k)
				break
			}
		}
	}
	sessionOverloadMem[key] = sessionOverloadMemEntry{
		state:     state,
		expiresAt: now.Add(ttl),
	}
}

func deleteSessionOverloadState(key string) {
	if useSessionOverloadRedis() {
		_ = common.RedisDel(key)
		return
	}
	sessionOverloadMu.Lock()
	delete(sessionOverloadMem, key)
	sessionOverloadMu.Unlock()
}

func sanitizeSessionSeed(raw string) string {
	val := strings.TrimSpace(raw)
	if val == "" || len(val) > maxSessionSeedLength {
		return ""
	}
	for i := 0; i < len(val); i++ {
		if val[i] < 0x20 || val[i] == 0x7f {
			return ""
		}
	}
	return val
}

// GetSessionOverloadEpoch returns the active sticky rotation epoch for (tenant, rawSeed).
// Returns 0 when disabled or when the session has not triggered the overload breaker.
func GetSessionOverloadEpoch(tenant, rawSeed string) int {
	if sessionOverloadRotateThreshold() <= 0 {
		return 0
	}
	rawSeed = sanitizeSessionSeed(rawSeed)
	if rawSeed == "" {
		return 0
	}
	if tenant == "" {
		tenant = "anon"
	}
	state, ok := loadSessionOverloadState(sessionOverloadStorageKey(tenant, rawSeed))
	if !ok || state.Epoch <= 0 {
		return 0
	}
	return state.Epoch
}

// ResolveSaltedOpenAISessionID records the original (tenant, rawSeed) on the
// Gin context for outcome tracking and returns the effective session ID.
// When epoch == 0 (the normal healthy case), rawSeed is returned unchanged and
// rotated is false.
func ResolveSaltedOpenAISessionID(c *gin.Context, tenant, rawSeed string) (effective string, rotated bool) {
	rawSeed = sanitizeSessionSeed(rawSeed)
	if rawSeed == "" {
		if c != nil {
			common.SetContextKey(c, constant.ContextKeyOpenAISessionSalted, "")
		}
		return "", false
	}
	if tenant == "" {
		tenant = "anon"
	}
	if c != nil {
		common.SetContextKey(c, constant.ContextKeyOpenAISessionTenant, tenant)
		common.SetContextKey(c, constant.ContextKeyOpenAISessionSeed, rawSeed)
	}
	epoch := GetSessionOverloadEpoch(tenant, rawSeed)
	if epoch <= 0 {
		if c != nil {
			common.SetContextKey(c, constant.ContextKeyOpenAISessionSalted, "")
		}
		return rawSeed, false
	}
	salted := DeriveEpochSessionID(rawSeed, epoch)
	if c != nil {
		common.SetContextKey(c, constant.ContextKeyOpenAISessionSalted, salted)
	}
	return salted, true
}

// IsSessionOverloadError reports whether err represents an upstream overload
// failure that could indicate an OpenAI session/prompt_cache_key black hole.
// Account-pool exhaustion ("no eligible account" / account_capacity_unavailable)
// is explicitly excluded so pool outages do not unnecessarily bust prompt caches.
func IsSessionOverloadError(err *types.NewAPIError) bool {
	if err == nil || IsAccountCapacityUnavailable(err) || err.GetErrorCode() == ErrorCodeConcurrencyQueueTimeout {
		return false
	}
	if err.GetErrorCode() == ErrorCodePreOutputOverload {
		return true
	}
	if upstream, ok := err.RelayError.(types.OpenAIError); ok {
		return IsUpstreamSessionOverload(upstream, err.StatusCode)
	}
	if err.StatusCode == http.StatusServiceUnavailable || err.StatusCode == 529 {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "overloaded") || strings.Contains(msg, "server_is_overloaded") {
			return true
		}
	}
	return false
}

// IsUpstreamSessionOverload matches OpenAI upstream overload signals while
// excluding gateway pool-exhaustion signals (account_capacity_unavailable / no eligible account).
func IsUpstreamSessionOverload(upstream types.OpenAIError, status int) bool {
	if IsConcurrencyQueueTimeout(upstream) {
		return false
	}
	code, _ := upstream.Code.(string)
	for _, kind := range []string{code, upstream.Type} {
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "account_capacity_unavailable", "quota_exhausted", "usage_limit_reached", "insufficient_quota", "context_length_exceeded", "invalid_request_error":
			return false
		case "server_is_overloaded", "slow_down", "overloaded_error":
			return true
		}
	}
	msg := strings.ToLower(upstream.Message)
	if strings.Contains(msg, "no eligible account") || strings.Contains(msg, "account_capacity_unavailable") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(upstream.Type), "service_unavailable_error") {
		return strings.Contains(msg, "overload") || strings.Contains(msg, "capacity") || status == http.StatusServiceUnavailable
	}
	return strings.Contains(msg, "overloaded") || strings.Contains(msg, "server_is_overloaded")
}

// RecordSessionOverloadFailure records a consecutive upstream overload failure
// for the stateless OpenAI session tracked on c. Once consecutive failures reach
// OPENAI_SESSION_OVERLOAD_ROTATE_THRESHOLD, the sticky epoch is incremented so
// subsequent attempts/turns rotate prompt_cache_key and session_id to a fresh
// deterministic UUID.
func RecordSessionOverloadFailure(c *gin.Context) {
	if c == nil {
		return
	}
	threshold := sessionOverloadRotateThreshold()
	if threshold <= 0 {
		return
	}
	if common.GetContextKeyString(c, constant.ContextKeyPreviousResponseID) != "" ||
		common.GetContextKeyInt(c, constant.ContextKeyResponsesBoundChannel) != 0 {
		return
	}
	rawSeed := sanitizeSessionSeed(common.GetContextKeyString(c, constant.ContextKeyOpenAISessionSeed))
	if rawSeed == "" {
		return
	}
	tenant := common.GetContextKeyString(c, constant.ContextKeyOpenAISessionTenant)
	if tenant == "" {
		tenant = "anon"
	}

	key := sessionOverloadStorageKey(tenant, rawSeed)
	window := sessionOverloadFailureWindow()
	epochTTL := sessionOverloadEpochTTL()
	now := time.Now()

	state, ok := loadSessionOverloadState(key)
	if ok && state.UpdatedAt > 0 && now.Sub(time.Unix(state.UpdatedAt, 0)) > window {
		// Stale failure streak outside the failure window resets consecutive count,
		// while preserving an active sticky epoch.
		state.Failures = 0
	}
	state.Failures++
	state.UpdatedAt = now.Unix()

	rotated := false
	if state.Failures >= threshold {
		state.Epoch++
		state.Failures = 0
		rotated = true
	}

	ttl := window
	if state.Epoch > 0 && epochTTL > ttl {
		ttl = epochTTL
	}
	saveSessionOverloadState(key, state, ttl)

	if rotated {
		logger.LogInfo(c, common.LogText("openai session overload breaker rotated epoch=%d for tenant=%s seed_prefix=%s (threshold=%d, ttl=%s)",
			state.Epoch, tenant, seedLogPrefix(rawSeed), threshold, ttl))
	}
}

// RecordSessionOverloadSuccess resets consecutive overload failures for the
// tracked session and refreshes the active sticky epoch TTL so subsequent turns
// stay on the healthy shard/account with high prompt cache reuse.
func RecordSessionOverloadSuccess(c *gin.Context) {
	if c == nil || sessionOverloadRotateThreshold() <= 0 {
		return
	}
	rawSeed := sanitizeSessionSeed(common.GetContextKeyString(c, constant.ContextKeyOpenAISessionSeed))
	if rawSeed == "" {
		return
	}
	tenant := common.GetContextKeyString(c, constant.ContextKeyOpenAISessionTenant)
	if tenant == "" {
		tenant = "anon"
	}

	key := sessionOverloadStorageKey(tenant, rawSeed)
	state, ok := loadSessionOverloadState(key)
	if !ok {
		return
	}
	if state.Epoch <= 0 {
		if state.Failures > 0 {
			deleteSessionOverloadState(key)
		}
		return
	}
	state.Failures = 0
	state.UpdatedAt = time.Now().Unix()
	saveSessionOverloadState(key, state, sessionOverloadEpochTTL())
}

func seedLogPrefix(seed string) string {
	if len(seed) <= 12 {
		return seed
	}
	return seed[:12]
}

func resetSessionOverloadBreakerForTest() {
	sessionOverloadMu.Lock()
	sessionOverloadMem = make(map[string]sessionOverloadMemEntry)
	sessionOverloadMu.Unlock()
}
