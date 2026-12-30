package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting"
	"github.com/go-redis/redis/v8"
)

const (
	userConcurrencyLease          = 10 * time.Minute
	userConcurrencyQueueHeartbeat = 5 * time.Second
	userConcurrencyQueuePoll      = 300 * time.Millisecond
	userConcurrencyNotifyChannel  = "newapi:conc:notify"
)

func ResolveUserMaxConcurrency(userMax int) int {
	if userMax == 0 {
		userMax = int(setting.DefaultUserMaxConcurrency.Load())
	}
	return max(0, userMax)
}

func ResolveUserConcurrencyQueueTimeout() time.Duration {
	seconds := setting.UserConcurrencyQueueTimeoutSeconds.Load()
	if seconds <= 0 {
		return 0
	}
	if seconds > setting.MaxUserConcurrencyQueueTimeoutSeconds {
		seconds = setting.MaxUserConcurrencyQueueTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

func ResolveUserConcurrencyMaxQueueSize(limit int) int {
	if limit <= 0 {
		return 0
	}
	size := int(setting.UserConcurrencyMaxQueueSize.Load())
	if size <= 0 {
		return limit
	}
	if size > setting.MaxUserConcurrencyMaxQueueSize {
		return setting.MaxUserConcurrencyMaxQueueSize
	}
	return size
}

const acquireUserSlotScript = `
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', ARGV[1])
local cur = redis.call('ZCARD', KEYS[1])
if redis.call('ZSCORE', KEYS[1], ARGV[4]) then
  redis.call('ZADD', KEYS[1], 'XX', ARGV[3], ARGV[4])
  redis.call('PEXPIRE', KEYS[1], ARGV[5])
  return {1, cur}
end
if cur >= tonumber(ARGV[2]) then return {0, cur} end
redis.call('ZADD', KEYS[1], ARGV[3], ARGV[4])
redis.call('PEXPIRE', KEYS[1], ARGV[5])
return {1, cur + 1}`

// acquireOrQueueUserSlotScript coordinates active slots (KEYS[1]), a FIFO wait
// queue ordered by enqueue timestamp (KEYS[2]), and per-waiter liveness leases
// (KEYS[3]) so crashed pods are evicted within userConcurrencyQueueHeartbeat.
// Returns {status, activeCount, rankOrQueueLen}:
//
//	status=1: acquired active slot
//	status=2: waiting in FIFO queue
//	status=0: queue full, reject immediately
const acquireOrQueueUserSlotScript = `
local now = tonumber(ARGV[1])
local limit = tonumber(ARGV[2])
local activeExpire = tonumber(ARGV[3])
local token = ARGV[4]
local activeLease = tonumber(ARGV[5])
local maxQueue = tonumber(ARGV[6])
local enqueueScore = tonumber(ARGV[7])
local qHeartbeatExpire = tonumber(ARGV[8])
local qKeyTTL = tonumber(ARGV[9])

redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now)
local dead = redis.call('ZRANGEBYSCORE', KEYS[3], '-inf', now)
for _, m in ipairs(dead) do
  redis.call('ZREM', KEYS[2], m)
  redis.call('ZREM', KEYS[3], m)
end

local active = redis.call('ZCARD', KEYS[1])
if redis.call('ZSCORE', KEYS[1], token) then
  redis.call('ZADD', KEYS[1], 'XX', activeExpire, token)
  redis.call('PEXPIRE', KEYS[1], activeLease)
  redis.call('ZREM', KEYS[2], token)
  redis.call('ZREM', KEYS[3], token)
  return {1, active, 0}
end

local free = limit - active
local rank = redis.call('ZRANK', KEYS[2], token)
if rank then
  if free > 0 and rank < free then
    redis.call('ZREM', KEYS[2], token)
    redis.call('ZREM', KEYS[3], token)
    redis.call('ZADD', KEYS[1], activeExpire, token)
    redis.call('PEXPIRE', KEYS[1], activeLease)
    return {1, active + 1, 0}
  end
  redis.call('ZADD', KEYS[3], qHeartbeatExpire, token)
  redis.call('PEXPIRE', KEYS[2], qKeyTTL)
  redis.call('PEXPIRE', KEYS[3], qKeyTTL)
  return {2, active, rank}
end

local qlen = redis.call('ZCARD', KEYS[2])
if free > qlen then
  redis.call('ZADD', KEYS[1], activeExpire, token)
  redis.call('PEXPIRE', KEYS[1], activeLease)
  return {1, active + 1, 0}
end

if maxQueue <= 0 or qlen >= maxQueue then
  return {0, active, qlen}
end

redis.call('ZADD', KEYS[2], enqueueScore, token)
redis.call('ZADD', KEYS[3], qHeartbeatExpire, token)
redis.call('PEXPIRE', KEYS[2], qKeyTTL)
redis.call('PEXPIRE', KEYS[3], qKeyTTL)
local newRank = redis.call('ZRANK', KEYS[2], token) or qlen
return {2, active, newRank}`

const releaseUserSlotAndNotifyScript = `
redis.call('ZREM', KEYS[1], ARGV[1])
if redis.call('ZCARD', KEYS[2]) > 0 then
  redis.call('PUBLISH', ARGV[2], ARGV[3])
end
return 1`

const leaveUserQueueAndNotifyScript = `
redis.call('ZREM', KEYS[1], ARGV[1])
redis.call('ZREM', KEYS[2], ARGV[1])
if redis.call('ZCARD', KEYS[1]) > 0 then
  redis.call('PUBLISH', ARGV[2], ARGV[3])
end
return 1`

const renewUserSlotScript = `
if not redis.call('ZSCORE', KEYS[1], ARGV[2]) then return 0 end
redis.call('ZADD', KEYS[1], 'XX', ARGV[1], ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1`

type localUserQueueWaiter struct {
	ready chan struct{}
}

type localUserSlotState struct {
	active  int
	waiters []*localUserQueueWaiter
}

var localUserSlots = struct {
	sync.Mutex
	users map[int]*localUserSlotState
}{users: make(map[int]*localUserSlotState)}

var (
	ErrUserConcurrencyExceeded           = errors.New("user concurrency limit exceeded")
	ErrUserConcurrencyQueueTimeout       = errors.New("user concurrency queue wait timed out")
	ErrUserConcurrencyServerShuttingDown = errors.New("server is shutting down")
)

type redisSlotNotifyHub struct {
	mu      sync.Mutex
	client  *redis.Client
	cancel  context.CancelFunc
	waiters map[int]map[chan struct{}]struct{}
	total   int
}

var userSlotNotifyHub = &redisSlotNotifyHub{
	waiters: make(map[int]map[chan struct{}]struct{}),
}

func (h *redisSlotNotifyHub) subscribe(client *redis.Client, userID int) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.waiters[userID] == nil {
		h.waiters[userID] = make(map[chan struct{}]struct{})
	}
	h.waiters[userID][ch] = struct{}{}
	h.total++
	if h.client != client || h.cancel == nil {
		if h.cancel != nil {
			h.cancel()
		}
		subCtx, cancel := context.WithCancel(context.Background())
		h.client = client
		h.cancel = cancel
		go h.runSubscriber(subCtx, client)
	}
	h.mu.Unlock()

	return ch, sync.OnceFunc(func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if set := h.waiters[userID]; set != nil {
			if _, exists := set[ch]; exists {
				delete(set, ch)
				h.total--
				if len(set) == 0 {
					delete(h.waiters, userID)
				}
			}
		}
		if h.total == 0 && h.cancel != nil {
			h.cancel()
			h.cancel = nil
			h.client = nil
		}
	})
}

func (h *redisSlotNotifyHub) runSubscriber(ctx context.Context, client *redis.Client) {
	for {
		if ctx.Err() != nil {
			return
		}
		pubsub := client.Subscribe(ctx, userConcurrencyNotifyChannel)
		msgCh := pubsub.Channel()
		for {
			select {
			case <-ctx.Done():
				_ = pubsub.Close()
				return
			case msg, ok := <-msgCh:
				if !ok {
					_ = pubsub.Close()
					goto reconnect
				}
				uid, err := strconv.Atoi(msg.Payload)
				if err != nil {
					continue
				}
				h.broadcast(uid)
			}
		}
	reconnect:
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (h *redisSlotNotifyHub) broadcast(userID int) {
	h.mu.Lock()
	for ch := range h.waiters[userID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	h.mu.Unlock()
}

func serverShutdownDone(ctx context.Context) <-chan struct{} {
	if ctx == nil {
		return nil
	}
	if shutdownCtx, ok := ctx.Value(constant.ServerShutdownContextKey{}).(context.Context); ok && shutdownCtx != nil {
		return shutdownCtx.Done()
	}
	return nil
}

func isRedisTransportFailure(err error) bool {
	var netErr net.Error
	return errors.Is(err, context.Canceled) || errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// AcquireUserSlot returns an idempotent release function. When
// UserConcurrencyQueueTimeoutSeconds > 0, excess requests wait in a bounded
// per-user FIFO queue until a slot opens, the timeout expires, the client
// disconnects, or the server begins shutting down. Only transport failures fail
// open: Redis script and data errors remain server errors.
func AcquireUserSlot(ctx context.Context, userID, userMax int, requestID string) (func(), error) {
	return acquireUserSlot(ctx, userID, userMax, requestID, userConcurrencyLease)
}

func acquireUserSlot(ctx context.Context, userID, userMax int, requestID string, lease time.Duration) (func(), error) {
	return acquireUserSlotWithQueue(ctx, userID, userMax, requestID, lease, ResolveUserConcurrencyQueueTimeout(), userConcurrencyQueueHeartbeat, userConcurrencyQueuePoll)
}

func acquireUserSlotWithQueue(ctx context.Context, userID, userMax int, requestID string, lease, queueTimeout, queueHeartbeat, pollInterval time.Duration) (func(), error) {
	limit := ResolveUserMaxConcurrency(userMax)
	if limit == 0 {
		return func() {}, nil
	}
	maxQueue := ResolveUserConcurrencyMaxQueueSize(limit)
	if client := common.RDB; common.RedisEnabled && client != nil {
		return acquireUserSlotRedis(ctx, client, userID, limit, maxQueue, requestID, lease, queueTimeout, queueHeartbeat, pollInterval)
	}
	return acquireUserSlotMemory(ctx, userID, limit, maxQueue, queueTimeout)
}

func acquireUserSlotRedis(ctx context.Context, client *redis.Client, userID, limit, maxQueue int, requestID string, lease, queueTimeout, queueHeartbeat, pollInterval time.Duration) (func(), error) {
	token := requestID + ":" + common.GetUUID()
	activeKey := fmt.Sprintf("newapi:conc:user:%d", userID)
	queueKey := fmt.Sprintf("newapi:conc:queue:user:%d", userID)
	qLeaseKey := fmt.Sprintf("newapi:conc:qlease:user:%d", userID)
	uidStr := strconv.Itoa(userID)

	removeActive := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := client.Eval(cleanupCtx, releaseUserSlotAndNotifyScript, []string{activeKey, queueKey}, token, userConcurrencyNotifyChannel, uidStr).Err(); err != nil {
			common.SysError(fmt.Sprintf("user concurrency release failed: %v", err))
		}
	}
	leaveQueue := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := client.Eval(cleanupCtx, leaveUserQueueAndNotifyScript, []string{queueKey, qLeaseKey}, token, userConcurrencyNotifyChannel, uidStr).Err(); err != nil {
			common.SysError(fmt.Sprintf("user concurrency queue cleanup failed: %v", err))
		}
	}

	startLeaseRenewal := func() func() {
		leaseCtx, stop := context.WithCancel(ctx)
		go func() {
			ticker := time.NewTicker(lease / 3)
			defer ticker.Stop()
			for {
				select {
				case <-leaseCtx.Done():
					return
				case <-ticker.C:
					renewed, err := client.Eval(leaseCtx, renewUserSlotScript, []string{activeKey}, time.Now().Add(lease).UnixMilli(), token, lease.Milliseconds()).Int()
					if err != nil {
						if leaseCtx.Err() != nil {
							return
						}
						common.SysError(fmt.Sprintf("user concurrency renewal failed: %v", err))
					} else if renewed == 0 {
						return
					}
				}
			}
		}()
		return sync.OnceFunc(func() { stop(); removeActive() })
	}

	if queueTimeout <= 0 {
		now := time.Now()
		result, err := client.Eval(ctx, acquireUserSlotScript, []string{activeKey}, now.UnixMilli(), limit, now.Add(lease).UnixMilli(), token, lease.Milliseconds()).Int64Slice()
		if err != nil {
			removeActive()
			if isRedisTransportFailure(err) {
				common.SysError(fmt.Sprintf("user concurrency Redis transport failure: %v", err))
				return func() {}, nil
			}
			return nil, err
		}
		if result[0] == 0 {
			return nil, ErrUserConcurrencyExceeded
		}
		return startLeaseRenewal(), nil
	}

	shutdownDone := serverShutdownDone(ctx)
	enqueueScore := time.Now().UnixMicro()
	qKeyTTL := max(queueHeartbeat*2, 15*time.Second)
	tryAcquire := func() (int64, error) {
		now := time.Now()
		res, err := client.Eval(
			ctx,
			acquireOrQueueUserSlotScript,
			[]string{activeKey, queueKey, qLeaseKey},
			now.UnixMilli(),
			limit,
			now.Add(lease).UnixMilli(),
			token,
			lease.Milliseconds(),
			maxQueue,
			enqueueScore,
			now.Add(queueHeartbeat).UnixMilli(),
			qKeyTTL.Milliseconds(),
		).Int64Slice()
		if err != nil {
			return -1, err
		}
		return res[0], nil
	}

	status, err := tryAcquire()
	if err != nil {
		if ctx.Err() != nil {
			leaveQueue()
			return nil, ctx.Err()
		}
		removeActive()
		leaveQueue()
		if isRedisTransportFailure(err) {
			common.SysError(fmt.Sprintf("user concurrency Redis transport failure: %v", err))
			return func() {}, nil
		}
		return nil, err
	}
	switch status {
	case 1:
		return startLeaseRenewal(), nil
	case 0:
		return nil, ErrUserConcurrencyExceeded
	}

	// Entered FIFO wait queue (status == 2). Ensure cleanup on any non-acquired exit.
	acquired := false
	defer func() {
		if !acquired {
			leaveQueue()
		}
	}()

	notifyCh, unsubscribe := userSlotNotifyHub.subscribe(client, userID)
	defer unsubscribe()

	deadline := time.NewTimer(queueTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-shutdownDone:
			return nil, ErrUserConcurrencyServerShuttingDown
		case <-deadline.C:
			return nil, ErrUserConcurrencyQueueTimeout
		case <-notifyCh:
		case <-ticker.C:
		}

		status, err = tryAcquire()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if isRedisTransportFailure(err) {
				common.SysError(fmt.Sprintf("user concurrency Redis transport failure: %v", err))
				return func() {}, nil
			}
			return nil, err
		}
		if status == 1 {
			acquired = true
			return startLeaseRenewal(), nil
		}
		if status == 0 {
			return nil, ErrUserConcurrencyExceeded
		}
	}
}

func wakeMemoryWaitersLocked(state *localUserSlotState, limit int) {
	free := limit - state.active
	for i := 0; i < len(state.waiters) && i < free; i++ {
		select {
		case state.waiters[i].ready <- struct{}{}:
		default:
		}
	}
}

func acquireUserSlotMemory(ctx context.Context, userID, limit, maxQueue int, queueTimeout time.Duration) (func(), error) {
	release := sync.OnceFunc(func() {
		localUserSlots.Lock()
		defer localUserSlots.Unlock()
		state := localUserSlots.users[userID]
		if state == nil {
			return
		}
		if state.active > 0 {
			state.active--
		}
		if len(state.waiters) > 0 {
			wakeMemoryWaitersLocked(state, limit)
			return
		}
		if state.active == 0 {
			delete(localUserSlots.users, userID)
		}
	})

	localUserSlots.Lock()
	state := localUserSlots.users[userID]
	if state == nil {
		state = &localUserSlotState{}
		localUserSlots.users[userID] = state
	}
	if limit-state.active > len(state.waiters) {
		state.active++
		localUserSlots.Unlock()
		return release, nil
	}
	if queueTimeout <= 0 || maxQueue <= 0 || len(state.waiters) >= maxQueue {
		if state.active == 0 && len(state.waiters) == 0 {
			delete(localUserSlots.users, userID)
		}
		localUserSlots.Unlock()
		return nil, ErrUserConcurrencyExceeded
	}
	waiter := &localUserQueueWaiter{ready: make(chan struct{}, 1)}
	state.waiters = append(state.waiters, waiter)
	localUserSlots.Unlock()

	removeWaiter := func() {
		localUserSlots.Lock()
		defer localUserSlots.Unlock()
		st := localUserSlots.users[userID]
		if st == nil {
			return
		}
		for i, w := range st.waiters {
			if w == waiter {
				st.waiters = append(st.waiters[:i], st.waiters[i+1:]...)
				break
			}
		}
		if len(st.waiters) > 0 {
			wakeMemoryWaitersLocked(st, limit)
		} else if st.active == 0 {
			delete(localUserSlots.users, userID)
		}
	}

	shutdownDone := serverShutdownDone(ctx)
	deadline := time.NewTimer(queueTimeout)
	defer deadline.Stop()

	for {
		select {
		case <-ctx.Done():
			removeWaiter()
			return nil, ctx.Err()
		case <-shutdownDone:
			removeWaiter()
			return nil, ErrUserConcurrencyServerShuttingDown
		case <-deadline.C:
			removeWaiter()
			return nil, ErrUserConcurrencyQueueTimeout
		case <-waiter.ready:
			localUserSlots.Lock()
			st := localUserSlots.users[userID]
			if st != nil {
				rank := -1
				for i, w := range st.waiters {
					if w == waiter {
						rank = i
						break
					}
				}
				free := limit - st.active
				if rank >= 0 && free > 0 && rank < free {
					st.waiters = append(st.waiters[:rank], st.waiters[rank+1:]...)
					st.active++
					localUserSlots.Unlock()
					return release, nil
				}
			}
			localUserSlots.Unlock()
		}
	}
}
