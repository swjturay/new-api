package cachex

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/samber/hot"
)

const (
	defaultRedisOpTimeout   = 2 * time.Second
	defaultRedisScanTimeout = 30 * time.Second
	defaultRedisDelTimeout  = 10 * time.Second
	memTentativePruneLimit  = 4096
)

var deleteIfMatchesScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) ~= ARGV[1] then
	return 0
end
local maxTTL = tonumber(ARGV[2])
if maxTTL and maxTTL > 0 then
	local ttl = redis.call("PTTL", KEYS[1])
	if ttl < 0 or ttl > maxTTL then
		return 0
	end
end
return redis.call("UNLINK", KEYS[1])
`)

type HybridCacheConfig[V any] struct {
	Namespace Namespace

	// Redis is used when RedisEnabled returns true (or RedisEnabled is nil) and Redis is not nil.
	Redis        *redis.Client
	RedisCodec   ValueCodec[V]
	RedisEnabled func() bool

	// Memory builds a hot cache used when Redis is disabled. Keys stored in memory are fully namespaced.
	Memory func() *hot.HotCache[string, V]
}

// HybridCache is a small helper that uses Redis when enabled, otherwise falls back to in-memory hot cache.
type HybridCache[V any] struct {
	ns Namespace

	redis        *redis.Client
	redisCodec   ValueCodec[V]
	redisEnabled func() bool

	insertMu     sync.Mutex
	memOnce      sync.Once
	memInit      func() *hot.HotCache[string, V]
	mem          *hot.HotCache[string, V]
	memTentative map[string]time.Time
}

func NewHybridCache[V any](cfg HybridCacheConfig[V]) *HybridCache[V] {
	return &HybridCache[V]{
		ns:           cfg.Namespace,
		redis:        cfg.Redis,
		redisCodec:   cfg.RedisCodec,
		redisEnabled: cfg.RedisEnabled,
		memInit:      cfg.Memory,
	}
}

func (c *HybridCache[V]) FullKey(key string) string {
	return c.ns.FullKey(key)
}

func (c *HybridCache[V]) redisOn() bool {
	if c.redis == nil || c.redisCodec == nil {
		return false
	}
	if c.redisEnabled == nil {
		return true
	}
	return c.redisEnabled()
}

func (c *HybridCache[V]) memCache() *hot.HotCache[string, V] {
	c.memOnce.Do(func() {
		if c.memInit == nil {
			c.mem = hot.NewHotCache[string, V](hot.LRU, 1).Build()
			return
		}
		c.mem = c.memInit()
	})
	return c.mem
}

func (c *HybridCache[V]) Get(key string) (value V, found bool, err error) {
	full := c.ns.FullKey(key)
	if full == "" {
		var zero V
		return zero, false, nil
	}

	if c.redisOn() {
		ctx, cancel := context.WithTimeout(context.Background(), defaultRedisOpTimeout)
		defer cancel()

		raw, e := c.redis.Get(ctx, full).Result()
		if e == nil {
			v, decErr := c.redisCodec.Decode(raw)
			if decErr != nil {
				var zero V
				return zero, false, decErr
			}
			return v, true, nil
		}
		if errors.Is(e, redis.Nil) {
			var zero V
			return zero, false, nil
		}
		var zero V
		return zero, false, e
	}

	return c.memCache().Get(full)
}

func (c *HybridCache[V]) SetWithTTL(key string, v V, ttl time.Duration) error {
	full := c.ns.FullKey(key)
	if full == "" {
		return nil
	}
	if c.redisOn() {
		raw, err := c.redisCodec.Encode(v)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), defaultRedisOpTimeout)
		defer cancel()
		return c.redis.Set(ctx, full, raw, ttl).Err()
	}
	c.insertMu.Lock()
	defer c.insertMu.Unlock()
	c.memCache().SetWithTTL(full, v, ttl)
	delete(c.memTentative, full)
	return nil
}

// GetOrSetWithTTL atomically inserts v when key is absent, or returns the
// existing live value when another caller already bound the key.
func (c *HybridCache[V]) GetOrSetWithTTL(ctx context.Context, key string, v V, ttl time.Duration) (actual V, created bool, err error) {
	full := c.ns.FullKey(key)
	if full == "" {
		return v, false, nil
	}
	if c.redisOn() {
		raw, encErr := c.redisCodec.Encode(v)
		if encErr != nil {
			var zero V
			return zero, false, encErr
		}
		opCtx := ctx
		var cancel context.CancelFunc
		if opCtx == nil {
			opCtx, cancel = context.WithTimeout(context.Background(), defaultRedisOpTimeout)
			defer cancel()
		} else if _, hasDeadline := opCtx.Deadline(); !hasDeadline {
			opCtx, cancel = context.WithTimeout(opCtx, defaultRedisOpTimeout)
			defer cancel()
		}
		for range 2 {
			ok, setErr := c.redis.SetNX(opCtx, full, raw, ttl).Result()
			if setErr != nil {
				var zero V
				return zero, false, setErr
			}
			if ok {
				return v, true, nil
			}
			existingRaw, getErr := c.redis.Get(opCtx, full).Result()
			if errors.Is(getErr, redis.Nil) {
				// Key expired between SetNX and Get; retry once.
				continue
			}
			if getErr != nil {
				var zero V
				return zero, false, getErr
			}
			existing, decErr := c.redisCodec.Decode(existingRaw)
			if decErr != nil {
				var zero V
				return zero, false, decErr
			}
			return existing, false, nil
		}
		var zero V
		return zero, false, redis.Nil
	}

	c.insertMu.Lock()
	defer c.insertMu.Unlock()
	if ctx != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			var zero V
			return zero, false, ctxErr
		}
	}
	cache := c.memCache()
	if existing, found, getErr := cache.Get(full); getErr != nil || found {
		return existing, false, getErr
	}
	cache.SetWithTTL(full, v, ttl)
	now := time.Now()
	if c.memTentative == nil {
		c.memTentative = make(map[string]time.Time)
	} else if len(c.memTentative) >= memTentativePruneLimit {
		for k, exp := range c.memTentative {
			if !exp.After(now) {
				delete(c.memTentative, k)
			}
		}
	}
	c.memTentative[full] = now.Add(ttl)
	return v, true, nil
}

// DeleteIfMatches atomically removes key only when its current value equals
// expected. When maxRemainingTTL > 0, removal is also skipped if the key has
// been promoted beyond that remaining TTL (or confirmed via SetWithTTL in
// memory mode).
func (c *HybridCache[V]) DeleteIfMatches(ctx context.Context, key string, expected V, maxRemainingTTL time.Duration) (bool, error) {
	full := c.ns.FullKey(key)
	if full == "" {
		return false, nil
	}
	if c.redisOn() {
		raw, encErr := c.redisCodec.Encode(expected)
		if encErr != nil {
			return false, encErr
		}
		opCtx := ctx
		var cancel context.CancelFunc
		if opCtx == nil {
			opCtx, cancel = context.WithTimeout(context.Background(), defaultRedisOpTimeout)
			defer cancel()
		} else if _, hasDeadline := opCtx.Deadline(); !hasDeadline {
			opCtx, cancel = context.WithTimeout(opCtx, defaultRedisOpTimeout)
			defer cancel()
		}
		var maxTTLMs int64
		if maxRemainingTTL > 0 {
			maxTTLMs = maxRemainingTTL.Milliseconds()
		}
		deleted, err := deleteIfMatchesScript.Run(opCtx, c.redis, []string{full}, raw, maxTTLMs).Int64()
		if err != nil {
			return false, err
		}
		return deleted > 0, nil
	}

	c.insertMu.Lock()
	defer c.insertMu.Unlock()
	if ctx != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
	}
	cache := c.memCache()
	existing, found, err := cache.Get(full)
	if err != nil || !found {
		delete(c.memTentative, full)
		return false, err
	}
	if !reflect.DeepEqual(existing, expected) {
		return false, nil
	}
	if maxRemainingTTL > 0 {
		exp, tentative := c.memTentative[full]
		if !tentative || time.Until(exp) > maxRemainingTTL {
			return false, nil
		}
	}
	deleted := cache.Delete(full)
	delete(c.memTentative, full)
	return deleted, nil
}

// SetIfAbsentWithTTL preserves the first live binding when independent
// upstreams return the same object ID or requests finish concurrently.
func (c *HybridCache[V]) SetIfAbsentWithTTL(ctx context.Context, key string, v V, ttl time.Duration) error {
	full := c.ns.FullKey(key)
	if full == "" {
		return nil
	}
	if c.redisOn() {
		raw, err := c.redisCodec.Encode(v)
		if err != nil {
			return err
		}
		return c.redis.SetNX(ctx, full, raw, ttl).Err()
	}
	c.insertMu.Lock()
	defer c.insertMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	cache := c.memCache()
	if _, found, err := cache.Get(full); err != nil || found {
		return err
	}
	cache.SetWithTTL(full, v, ttl)
	return nil
}

// Keys returns keys with valid values. In Redis, it returns all matching keys.
func (c *HybridCache[V]) Keys() ([]string, error) {
	if c.redisOn() {
		return c.scanKeys(c.ns.MatchPattern())
	}
	return c.memCache().Keys(), nil
}

func (c *HybridCache[V]) scanKeys(match string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultRedisScanTimeout)
	defer cancel()

	var cursor uint64
	keys := make([]string, 0, 1024)
	for {
		k, next, err := c.redis.Scan(ctx, cursor, match, 1000).Result()
		if err != nil {
			return keys, err
		}
		keys = append(keys, k...)
		cursor = next
		if cursor == 0 {
			break
		}
	}
	return keys, nil
}

func (c *HybridCache[V]) Purge() error {
	if c.redisOn() {
		keys, err := c.scanKeys(c.ns.MatchPattern())
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			return nil
		}
		_, err = c.DeleteMany(keys)
		return err
	}

	c.insertMu.Lock()
	c.memCache().Purge()
	clear(c.memTentative)
	c.insertMu.Unlock()
	return nil
}

func (c *HybridCache[V]) DeleteByPrefix(prefix string) (int, error) {
	fullPrefix := c.ns.FullKey(prefix)
	if fullPrefix == "" {
		return 0, nil
	}
	if !strings.HasSuffix(fullPrefix, ":") {
		fullPrefix += ":"
	}

	if c.redisOn() {
		match := fullPrefix + "*"
		keys, err := c.scanKeys(match)
		if err != nil {
			return 0, err
		}
		if len(keys) == 0 {
			return 0, nil
		}

		res, err := c.DeleteMany(keys)
		if err != nil {
			return 0, err
		}
		deleted := 0
		for _, ok := range res {
			if ok {
				deleted++
			}
		}
		return deleted, nil
	}

	// In memory, we filter keys and bulk delete.
	allKeys := c.memCache().Keys()
	keys := make([]string, 0, 128)
	for _, k := range allKeys {
		if strings.HasPrefix(k, fullPrefix) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return 0, nil
	}
	res, _ := c.DeleteMany(keys)
	deleted := 0
	for _, ok := range res {
		if ok {
			deleted++
		}
	}
	return deleted, nil
}

// DeleteMany accepts either fully namespaced keys or raw keys and deletes them.
// It returns a map keyed by fully namespaced keys.
func (c *HybridCache[V]) DeleteMany(keys []string) (map[string]bool, error) {
	res := make(map[string]bool, len(keys))
	if len(keys) == 0 {
		return res, nil
	}

	fullKeys := make([]string, 0, len(keys))
	for _, k := range keys {
		k = c.ns.FullKey(k)
		if k == "" {
			continue
		}
		fullKeys = append(fullKeys, k)
	}
	if len(fullKeys) == 0 {
		return res, nil
	}

	if c.redisOn() {
		ctx, cancel := context.WithTimeout(context.Background(), defaultRedisDelTimeout)
		defer cancel()

		pipe := c.redis.Pipeline()
		cmds := make([]*redis.IntCmd, 0, len(fullKeys))
		for _, k := range fullKeys {
			// UNLINK is non-blocking vs DEL for large key batches.
			cmds = append(cmds, pipe.Unlink(ctx, k))
		}
		_, err := pipe.Exec(ctx)
		if err != nil && !errors.Is(err, redis.Nil) {
			return res, err
		}
		for i, cmd := range cmds {
			deleted := cmd != nil && cmd.Err() == nil && cmd.Val() > 0
			res[fullKeys[i]] = deleted
		}
		return res, nil
	}

	c.insertMu.Lock()
	defer c.insertMu.Unlock()
	res = c.memCache().DeleteMany(fullKeys)
	for _, k := range fullKeys {
		delete(c.memTentative, k)
	}
	return res, nil
}

func (c *HybridCache[V]) Capacity() (mainCacheCapacity int, missingCacheCapacity int) {
	if c.redisOn() {
		return 0, 0
	}
	return c.memCache().Capacity()
}

func (c *HybridCache[V]) Algorithm() (mainCacheAlgorithm string, missingCacheAlgorithm string) {
	if c.redisOn() {
		return "redis", ""
	}
	return c.memCache().Algorithm()
}
