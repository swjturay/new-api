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
	"github.com/QuantumNous/new-api/constant"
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

func TestUserConcurrencyQueueFIFOAndBounds(t *testing.T) {
	prevTimeout := setting.UserConcurrencyQueueTimeoutSeconds.Swap(5)
	prevMaxQ := setting.UserConcurrencyMaxQueueSize.Swap(2)
	t.Cleanup(func() {
		setting.UserConcurrencyQueueTimeoutSeconds.Store(prevTimeout)
		setting.UserConcurrencyMaxQueueSize.Store(prevMaxQ)
	})
	assert.Equal(t, 5*time.Second, ResolveUserConcurrencyQueueTimeout())
	assert.Equal(t, 2, ResolveUserConcurrencyMaxQueueSize(6))
	setting.UserConcurrencyMaxQueueSize.Store(0)
	assert.Equal(t, 6, ResolveUserConcurrencyMaxQueueSize(6))
	setting.UserConcurrencyMaxQueueSize.Store(2)

	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			old, enabled := common.RDB, common.RedisEnabled
			t.Cleanup(func() { common.RDB, common.RedisEnabled = old, enabled })
			common.RedisEnabled = backend == "redis"
			var mr *miniredis.Miniredis
			if common.RedisEnabled {
				mr = miniredis.RunT(t)
				common.RDB = redis.NewClient(&redis.Options{Addr: mr.Addr()})
				t.Cleanup(func() { assert.NoError(t, common.RDB.Close()) })
			}

			const uid = 701
			// Occupy the only active slot.
			hold, err := acquireUserSlotWithQueue(t.Context(), uid, 1, "active", userConcurrencyLease, 5*time.Second, 5*time.Second, 50*time.Millisecond)
			require.NoError(t, err)

			order := make(chan string, 2)
			rel1Ch := make(chan func(), 1)
			rel2Ch := make(chan func(), 1)
			errCh := make(chan error, 2)

			// Enqueue waiter 1 first.
			go func() {
				rel, err := acquireUserSlotWithQueue(t.Context(), uid, 1, "w1", userConcurrencyLease, 5*time.Second, 5*time.Second, 50*time.Millisecond)
				if err != nil {
					errCh <- err
					return
				}
				order <- "w1"
				rel1Ch <- rel
			}()
			require.Eventually(t, func() bool {
				if common.RedisEnabled {
					n, _ := common.RDB.ZCard(t.Context(), "newapi:conc:queue:user:701").Result()
					return n == 1
				}
				localUserSlots.Lock()
				defer localUserSlots.Unlock()
				return localUserSlots.users[uid] != nil && len(localUserSlots.users[uid].waiters) == 1
			}, 2*time.Second, 10*time.Millisecond)

			// Enqueue waiter 2 second (queue now full at maxQueue=2).
			go func() {
				rel, err := acquireUserSlotWithQueue(t.Context(), uid, 1, "w2", userConcurrencyLease, 5*time.Second, 5*time.Second, 50*time.Millisecond)
				if err != nil {
					errCh <- err
					return
				}
				order <- "w2"
				rel2Ch <- rel
			}()
			require.Eventually(t, func() bool {
				if common.RedisEnabled {
					n, _ := common.RDB.ZCard(t.Context(), "newapi:conc:queue:user:701").Result()
					return n == 2
				}
				localUserSlots.Lock()
				defer localUserSlots.Unlock()
				return localUserSlots.users[uid] != nil && len(localUserSlots.users[uid].waiters) == 2
			}, 2*time.Second, 10*time.Millisecond)

			// Third waiter must be rejected immediately because maxQueue=2 is full.
			_, err = acquireUserSlotWithQueue(t.Context(), uid, 1, "w3-overflow", userConcurrencyLease, 5*time.Second, 5*time.Second, 50*time.Millisecond)
			require.ErrorIs(t, err, ErrUserConcurrencyExceeded)

			// Release active slot -> w1 must acquire first (strict FIFO).
			hold()
			select {
			case first := <-order:
				assert.Equal(t, "w1", first)
			case err := <-errCh:
				require.NoError(t, err)
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for w1 to acquire")
			}
			rel1 := <-rel1Ch

			// Release w1 -> w2 acquires next.
			rel1()
			select {
			case second := <-order:
				assert.Equal(t, "w2", second)
			case err := <-errCh:
				require.NoError(t, err)
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for w2 to acquire")
			}
			rel2 := <-rel2Ch
			rel2()

			if mr != nil {
				n, err := common.RDB.ZCard(t.Context(), "newapi:conc:queue:user:701").Result()
				require.NoError(t, err)
				assert.Zero(t, n)
			}
		})
	}
}

func TestUserConcurrencyQueueExitPaths(t *testing.T) {
	prevMaxQ := setting.UserConcurrencyMaxQueueSize.Swap(2)
	t.Cleanup(func() { setting.UserConcurrencyMaxQueueSize.Store(prevMaxQ) })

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

			const uid = 702
			hold, err := acquireUserSlotWithQueue(t.Context(), uid, 1, "active", userConcurrencyLease, 5*time.Second, 5*time.Second, 30*time.Millisecond)
			require.NoError(t, err)
			defer hold()

			// 1. Queue wait timeout.
			_, err = acquireUserSlotWithQueue(t.Context(), uid, 1, "timeout-req", userConcurrencyLease, 80*time.Millisecond, 5*time.Second, 20*time.Millisecond)
			require.ErrorIs(t, err, ErrUserConcurrencyQueueTimeout)

			// 2. Client disconnect cancels wait immediately and frees queue slot.
			reqCtx, cancelReq := context.WithCancel(t.Context())
			doneCancel := make(chan error, 1)
			go func() {
				_, e := acquireUserSlotWithQueue(reqCtx, uid, 1, "cancel-req", userConcurrencyLease, 5*time.Second, 5*time.Second, 30*time.Millisecond)
				doneCancel <- e
			}()
			require.Eventually(t, func() bool {
				if common.RedisEnabled {
					n, _ := common.RDB.ZCard(t.Context(), "newapi:conc:queue:user:702").Result()
					return n == 1
				}
				localUserSlots.Lock()
				defer localUserSlots.Unlock()
				return localUserSlots.users[uid] != nil && len(localUserSlots.users[uid].waiters) == 1
			}, 2*time.Second, 10*time.Millisecond)
			cancelReq()
			require.ErrorIs(t, <-doneCancel, context.Canceled)

			// 3. Server shutdown exits queued waiter with ErrUserConcurrencyServerShuttingDown.
			shutdownCtx, stopServer := context.WithCancel(t.Context())
			reqWithShutdown := context.WithValue(t.Context(), constant.ServerShutdownContextKey{}, shutdownCtx)
			doneShutdown := make(chan error, 1)
			go func() {
				_, e := acquireUserSlotWithQueue(reqWithShutdown, uid, 1, "shutdown-req", userConcurrencyLease, 5*time.Second, 5*time.Second, 30*time.Millisecond)
				doneShutdown <- e
			}()
			require.Eventually(t, func() bool {
				if common.RedisEnabled {
					n, _ := common.RDB.ZCard(t.Context(), "newapi:conc:queue:user:702").Result()
					return n == 1
				}
				localUserSlots.Lock()
				defer localUserSlots.Unlock()
				return localUserSlots.users[uid] != nil && len(localUserSlots.users[uid].waiters) == 1
			}, 2*time.Second, 10*time.Millisecond)
			stopServer()
			require.ErrorIs(t, <-doneShutdown, ErrUserConcurrencyServerShuttingDown)

			// Queue must be completely empty after all 3 exit paths.
			if common.RedisEnabled {
				n, err := common.RDB.ZCard(t.Context(), "newapi:conc:queue:user:702").Result()
				require.NoError(t, err)
				assert.Zero(t, n)
			}
		})
	}
}

func TestUserConcurrencyQueueEvictsCrashedPodGhostWaiter(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	old, enabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = client, true
	t.Cleanup(func() { common.RDB, common.RedisEnabled = old, enabled; assert.NoError(t, client.Close()) })

	prevMaxQ := setting.UserConcurrencyMaxQueueSize.Swap(2)
	t.Cleanup(func() { setting.UserConcurrencyMaxQueueSize.Store(prevMaxQ) })

	const uid = 703
	queueKey := "newapi:conc:queue:user:703"
	qLeaseKey := "newapi:conc:qlease:user:703"

	// Inject a stale ghost waiter at rank 0 with an already-expired heartbeat.
	require.NoError(t, client.ZAdd(t.Context(), queueKey, &redis.Z{Score: 1, Member: "ghost-pod-waiter"}).Err())
	require.NoError(t, client.ZAdd(t.Context(), qLeaseKey, &redis.Z{Score: 1, Member: "ghost-pod-waiter"}).Err())

	// A live request must prune the dead ghost waiter and acquire the slot immediately.
	rel, err := acquireUserSlotWithQueue(t.Context(), uid, 1, "live-req", userConcurrencyLease, 5*time.Second, 5*time.Second, 50*time.Millisecond)
	require.NoError(t, err)
	defer rel()

	n, err := client.ZCard(t.Context(), queueKey).Result()
	require.NoError(t, err)
	assert.Zero(t, n, "expired ghost waiter must be pruned from FIFO queue")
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
