package cachex

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/samber/hot"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestIntHybridCache(t *testing.T, useRedis bool) (*HybridCache[int], *miniredis.Miniredis) {
	t.Helper()
	var mr *miniredis.Miniredis
	var rdb *redis.Client
	if useRedis {
		mr = miniredis.RunT(t)
		rdb = redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
	}
	cache := NewHybridCache[int](HybridCacheConfig[int]{
		Namespace:  Namespace("test:affinity:v1"),
		Redis:      rdb,
		RedisCodec: IntCodec{},
		RedisEnabled: func() bool {
			return useRedis
		},
		Memory: func() *hot.HotCache[string, int] {
			return hot.NewHotCache[string, int](hot.LRU, 1000).
				WithTTL(time.Hour).
				Build()
		},
	})
	return cache, mr
}

func TestHybridCacheGetOrSetWithTTL(t *testing.T) {
	for _, useRedis := range []bool{false, true} {
		name := "memory"
		if useRedis {
			name = "redis"
		}
		t.Run(name, func(t *testing.T) {
			cache, _ := newTestIntHybridCache(t, useRedis)
			ctx := context.Background()

			actual, created, err := cache.GetOrSetWithTTL(ctx, "sess-1", 101, 60*time.Second)
			require.NoError(t, err)
			assert.True(t, created)
			assert.Equal(t, 101, actual)

			// Competing caller sees the existing binding and does not overwrite it.
			actual, created, err = cache.GetOrSetWithTTL(ctx, "sess-1", 102, 60*time.Second)
			require.NoError(t, err)
			assert.False(t, created)
			assert.Equal(t, 101, actual)

			stored, found, err := cache.Get("sess-1")
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, 101, stored)
		})

		t.Run(name+"/concurrent", func(t *testing.T) {
			cache, _ := newTestIntHybridCache(t, useRedis)
			ctx := context.Background()

			const workers = 16
			results := make([]int, workers)
			var createdCount atomic.Int32
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range workers {
				wg.Go(func() {
					<-start
					actual, created, err := cache.GetOrSetWithTTL(ctx, "sess-race", 200+i, 60*time.Second)
					assert.NoError(t, err)
					if created {
						createdCount.Add(1)
					}
					results[i] = actual
				})
			}
			close(start)
			wg.Wait()

			assert.Equal(t, int32(1), createdCount.Load(), "exactly one caller must win the reservation")
			winner := results[0]
			assert.GreaterOrEqual(t, winner, 200)
			for i := range workers {
				assert.Equal(t, winner, results[i], "all concurrent callers must converge on the same winner")
			}
		})
	}
}

func TestHybridCacheDeleteIfMatches(t *testing.T) {
	for _, useRedis := range []bool{false, true} {
		name := "memory"
		if useRedis {
			name = "redis"
		}
		t.Run(name, func(t *testing.T) {
			cache, _ := newTestIntHybridCache(t, useRedis)
			ctx := context.Background()

			// 1. Tentative reservation matching value and TTL window is removed.
			_, created, err := cache.GetOrSetWithTTL(ctx, "sess-tentative", 101, 60*time.Second)
			require.NoError(t, err)
			require.True(t, created)

			deleted, err := cache.DeleteIfMatches(ctx, "sess-tentative", 102, 60*time.Second)
			require.NoError(t, err)
			assert.False(t, deleted, "mismatched value must not be deleted")

			deleted, err = cache.DeleteIfMatches(ctx, "sess-tentative", 101, 60*time.Second)
			require.NoError(t, err)
			assert.True(t, deleted, "matching tentative reservation must be released")

			_, found, err := cache.Get("sess-tentative")
			require.NoError(t, err)
			assert.False(t, found)

			// 2. Confirmed binding (promoted via SetWithTTL to full TTL) must NOT be deleted.
			_, created, err = cache.GetOrSetWithTTL(ctx, "sess-confirmed", 101, 60*time.Second)
			require.NoError(t, err)
			require.True(t, created)
			require.NoError(t, cache.SetWithTTL("sess-confirmed", 101, 1800*time.Second))

			deleted, err = cache.DeleteIfMatches(ctx, "sess-confirmed", 101, 60*time.Second)
			require.NoError(t, err)
			assert.False(t, deleted, "confirmed binding must not be deleted by a failing sibling")

			stored, found, err := cache.Get("sess-confirmed")
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, 101, stored)
		})
	}
}
