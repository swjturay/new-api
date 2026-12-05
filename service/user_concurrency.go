package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
)

const userConcurrencyLease = 10 * time.Minute

func ResolveUserMaxConcurrency(userMax int) int {
	if userMax == 0 {
		userMax = int(setting.DefaultUserMaxConcurrency.Load())
	}
	return max(0, userMax)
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

const renewUserSlotScript = `
if not redis.call('ZSCORE', KEYS[1], ARGV[2]) then return 0 end
redis.call('ZADD', KEYS[1], 'XX', ARGV[1], ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1`

var localUserSlots = struct {
	sync.Mutex
	active map[int]int
}{active: make(map[int]int)}

var ErrUserConcurrencyExceeded = errors.New("user concurrency limit exceeded")

// AcquireUserSlot returns an idempotent release function. Only transport
// failures fail open: Redis script and data errors remain server errors.
func AcquireUserSlot(ctx context.Context, userID, userMax int, requestID string) (func(), error) {
	return acquireUserSlot(ctx, userID, userMax, requestID, userConcurrencyLease)
}

func acquireUserSlot(ctx context.Context, userID, userMax int, requestID string, lease time.Duration) (func(), error) {
	limit := ResolveUserMaxConcurrency(userMax)
	if limit == 0 {
		return func() {}, nil
	}
	if client := common.RDB; common.RedisEnabled && client != nil {
		token := requestID + ":" + common.GetUUID()
		key := fmt.Sprintf("newapi:conc:user:%d", userID)
		now := time.Now()
		remove := func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := client.ZRem(cleanupCtx, key, token).Err(); err != nil {
				common.SysError(fmt.Sprintf("user concurrency release failed: %v", err))
			}
		}
		result, err := client.Eval(ctx, acquireUserSlotScript, []string{key}, now.UnixMilli(), limit, now.Add(lease).UnixMilli(), token, lease.Milliseconds()).Int64Slice()
		if err != nil {
			remove()
			var netErr net.Error
			if errors.Is(err, context.Canceled) || errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				common.SysError(fmt.Sprintf("user concurrency Redis transport failure: %v", err))
				return func() {}, nil
			}
			return nil, err
		}
		if result[0] == 0 {
			return nil, ErrUserConcurrencyExceeded
		}
		leaseCtx, stop := context.WithCancel(ctx)
		go func() {
			ticker := time.NewTicker(lease / 3)
			defer ticker.Stop()
			for {
				select {
				case <-leaseCtx.Done():
					return
				case <-ticker.C:
					renewed, err := client.Eval(leaseCtx, renewUserSlotScript, []string{key}, time.Now().Add(lease).UnixMilli(), token, lease.Milliseconds()).Int()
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
		return sync.OnceFunc(func() { stop(); remove() }), nil
	}
	localUserSlots.Lock()
	defer localUserSlots.Unlock()
	if localUserSlots.active[userID] >= limit {
		return nil, ErrUserConcurrencyExceeded
	}
	localUserSlots.active[userID]++
	return sync.OnceFunc(func() {
		localUserSlots.Lock()
		defer localUserSlots.Unlock()
		localUserSlots.active[userID]--
		if localUserSlots.active[userID] == 0 {
			delete(localUserSlots.active, userID)
		}
	}), nil
}
