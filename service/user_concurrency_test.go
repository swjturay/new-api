package service

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserConcurrencyLimit(t *testing.T) {
	previous := setting.DefaultUserMaxConcurrency.Swap(2)
	t.Cleanup(func() { setting.DefaultUserMaxConcurrency.Store(previous) })
	assert.Equal(t, 2, ResolveUserMaxConcurrency(0))
	assert.Equal(t, 3, ResolveUserMaxConcurrency(3))
	assert.Zero(t, ResolveUserMaxConcurrency(-1))
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			old, enabled := common.RDB, common.RedisEnabled
			t.Cleanup(func() { common.RDB, common.RedisEnabled = old, enabled })
			common.RedisEnabled = backend == "redis"
			if common.RedisEnabled {
				server := miniredis.RunT(t)
				common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
				t.Cleanup(func() { assert.NoError(t, common.RDB.Close()) })
			}
			var workers sync.WaitGroup
			releases := make(chan func(), 8)
			failures := make(chan error, 8)
			for range 8 {
				workers.Go(func() {
					release, err := AcquireUserSlot(t.Context(), 17, 0, "duplicate")
					if err != nil {
						failures <- err
					} else {
						releases <- release
					}
				})
			}
			workers.Wait()
			close(releases)
			close(failures)
			require.Len(t, releases, 2)
			require.Len(t, failures, 6)
			for err := range failures {
				assert.ErrorIs(t, err, ErrUserConcurrencyExceeded)
			}
			other, err := AcquireUserSlot(t.Context(), 18, 1, "separate-user")
			require.NoError(t, err)
			other()
			unlimited, err := AcquireUserSlot(t.Context(), 17, -1, "unlimited")
			require.NoError(t, err)
			unlimited()
			for release := range releases {
				release()
				release()
			}
			if common.RedisEnabled {
				key := "newapi:conc:user:17"
				require.NoError(t, common.RDB.ZAdd(t.Context(), key, &redis.Z{Score: 1, Member: "expired"}).Err())
			}
			release, err := AcquireUserSlot(t.Context(), 17, 1, "next")
			require.NoError(t, err)
			release()
			if common.RedisEnabled {
				key := "newapi:conc:user:17"
				require.NoError(t, common.RDB.Set(t.Context(), key, "invalid", 0).Err())
				_, err = AcquireUserSlot(t.Context(), 17, 1, "invalid")
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrUserConcurrencyExceeded)
			}
		})
	}
}

func TestUserConcurrencyActiveMemoryLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, err := AcquireUserSlot(t.Context(), 39, 1, "turn")
		require.NoError(t, err)
		time.Sleep(userConcurrencyLease)
		_, err = AcquireUserSlot(t.Context(), 39, 1, "turn")
		require.ErrorIs(t, err, ErrUserConcurrencyExceeded)
		first()
		second, err := AcquireUserSlot(t.Context(), 39, 1, "turn")
		require.NoError(t, err)
		second()
	})
}

func TestUserConcurrencyTransportFailure(t *testing.T) {
	old, enabled := common.RDB, common.RedisEnabled
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{MaxRetries: -1, Dialer: func(context.Context, string, string) (net.Conn, error) { return nil, io.EOF }})
	t.Cleanup(func() { assert.NoError(t, common.RDB.Close()); common.RDB, common.RedisEnabled = old, enabled })
	release, err := AcquireUserSlot(t.Context(), 47, 1, "unavailable")
	require.NoError(t, err)
	release()
}

func TestUserConcurrencyRedisLiveLease(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	old, enabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = client, true
	t.Cleanup(func() { common.RDB, common.RedisEnabled = old, enabled; assert.NoError(t, client.Close()) })
	ctx := t.Context()
	const lease = 300 * time.Millisecond
	release, err := acquireUserSlot(ctx, 41, 1, "stream", lease)
	require.NoError(t, err)
	defer release()
	key := "newapi:conc:user:41"
	members, err := client.ZRangeWithScores(ctx, key, 0, -1).Result()
	require.NoError(t, err)
	require.Len(t, members, 1)
	// Wait until the original lease would have been pruned by another acquire.
	time.Sleep(time.Until(time.UnixMilli(int64(members[0].Score))) + time.Millisecond)
	_, err = acquireUserSlot(ctx, 41, 1, "other", lease)
	require.ErrorIs(t, err, ErrUserConcurrencyExceeded)
	release()
	next, err := acquireUserSlot(ctx, 41, 1, "next", lease)
	require.NoError(t, err)
	next()
}

func TestUserConcurrencyRedisAcquireRetry(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	ctx := t.Context()
	for _, now := range []int64{100, 150} {
		result, err := client.Eval(ctx, acquireUserSlotScript, []string{"slots"}, now, 1, now+200, "same-member", 200).Int64Slice()
		require.NoError(t, err)
		assert.Equal(t, []int64{1, 1}, result)
	}
	score, err := client.ZScore(ctx, "slots", "same-member").Result()
	require.NoError(t, err)
	assert.Equal(t, float64(350), score)
	require.NoError(t, client.ZRem(ctx, "slots", "same-member").Err())
	assert.False(t, server.Exists("slots"))
}

// lostAcquireReply cancels the caller after Redis has accepted the acquire.
type lostAcquireReply struct {
	cancel context.CancelFunc
}

func (lostAcquireReply) BeforeProcess(ctx context.Context, _ redis.Cmder) (context.Context, error) {
	return ctx, nil
}

func (hook lostAcquireReply) AfterProcess(_ context.Context, cmd redis.Cmder) error {
	if cmd.Name() == "eval" && cmd.Err() == nil {
		hook.cancel()
		return io.EOF
	}
	return nil
}

func (lostAcquireReply) BeforeProcessPipeline(ctx context.Context, _ []redis.Cmder) (context.Context, error) {
	return ctx, nil
}

func (lostAcquireReply) AfterProcessPipeline(context.Context, []redis.Cmder) error {
	return nil
}

func TestUserConcurrencyLostAcquireReply(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	old, enabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = client, true
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = old, enabled
		assert.NoError(t, client.Close())
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client.AddHook(lostAcquireReply{cancel})
	release, err := AcquireUserSlot(ctx, 47, 1, "lost")
	require.NoError(t, err)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	assert.False(t, server.Exists("newapi:conc:user:47"))
	release()
}
