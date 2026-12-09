package common

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/require"
)

func TestVerificationCodeMemoryFallback(t *testing.T) {
	origRedisEnabled := RedisEnabled
	origRDB := RDB
	origValidMinutes := VerificationValidMinutes
	t.Cleanup(func() {
		RedisEnabled = origRedisEnabled
		RDB = origRDB
		VerificationValidMinutes = origValidMinutes
		DeleteKey("mem@example.com", PasswordResetPurpose)
	})

	RedisEnabled = false
	RDB = nil
	VerificationValidMinutes = 10

	RegisterVerificationCodeWithKey("mem@example.com", "token-abc", PasswordResetPurpose)
	require.True(t, VerifyCodeWithKey("mem@example.com", "token-abc", PasswordResetPurpose))
	require.False(t, VerifyCodeWithKey("mem@example.com", "wrong", PasswordResetPurpose))

	// Wrong token must not invalidate the active code.
	require.False(t, ConsumeCodeWithKey("mem@example.com", "wrong", PasswordResetPurpose))
	require.True(t, VerifyCodeWithKey("mem@example.com", "token-abc", PasswordResetPurpose))

	// Single-use consume succeeds once, replay fails.
	require.True(t, ConsumeCodeWithKey("mem@example.com", "token-abc", PasswordResetPurpose))
	require.False(t, ConsumeCodeWithKey("mem@example.com", "token-abc", PasswordResetPurpose))
}

func TestVerificationCodeRedisSharedAcrossReplicas(t *testing.T) {
	mr := miniredis.RunT(t)

	origRedisEnabled := RedisEnabled
	origRDB := RDB
	origValidMinutes := VerificationValidMinutes
	t.Cleanup(func() {
		RedisEnabled = origRedisEnabled
		RDB = origRDB
		VerificationValidMinutes = origValidMinutes
	})

	clientA := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	clientB := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() {
		_ = clientA.Close()
		_ = clientB.Close()
	})

	RedisEnabled = true
	VerificationValidMinutes = 10

	// Replica A registers password reset token.
	RDB = clientA
	const email = "dingzichen@h-partners.com"
	const token = "secret-reset-token-123456"
	RegisterVerificationCodeWithKey(email, token, PasswordResetPurpose)

	// Token stored in Redis must be hashed, never raw plaintext.
	rawStored, err := mr.Get(verificationRedisKey(PasswordResetPurpose, email))
	require.NoError(t, err)
	require.NotEqual(t, token, rawStored)
	require.Equal(t, hashVerificationCode(token), rawStored)

	// Replica B verifies and consumes atomically.
	RDB = clientB
	require.True(t, VerifyCodeWithKey(email, token, PasswordResetPurpose))
	require.False(t, ConsumeCodeWithKey(email, "wrong-token", PasswordResetPurpose))
	require.True(t, VerifyCodeWithKey(email, token, PasswordResetPurpose))

	require.True(t, ConsumeCodeWithKey(email, token, PasswordResetPurpose))
	require.False(t, ConsumeCodeWithKey(email, token, PasswordResetPurpose))
	require.False(t, mr.Exists(verificationRedisKey(PasswordResetPurpose, email)))
}

func TestVerificationCodeRedisConcurrentConsumeSingleUse(t *testing.T) {
	mr := miniredis.RunT(t)

	origRedisEnabled := RedisEnabled
	origRDB := RDB
	origValidMinutes := VerificationValidMinutes
	t.Cleanup(func() {
		RedisEnabled = origRedisEnabled
		RDB = origRDB
		VerificationValidMinutes = origValidMinutes
	})

	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	RedisEnabled = true
	RDB = client
	VerificationValidMinutes = 10

	const email = "race@hisilicon.com"
	const token = "race-token-xyz"
	RegisterVerificationCodeWithKey(email, token, PasswordResetPurpose)

	const workers = 20
	var successes int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if ConsumeCodeWithKey(email, token, PasswordResetPurpose) {
				atomic.AddInt32(&successes, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	require.Equal(t, int32(1), successes)
}

func TestVerificationCodeRedisExpiryOverwriteAndDelete(t *testing.T) {
	mr := miniredis.RunT(t)

	origRedisEnabled := RedisEnabled
	origRDB := RDB
	origValidMinutes := VerificationValidMinutes
	t.Cleanup(func() {
		RedisEnabled = origRedisEnabled
		RDB = origRDB
		VerificationValidMinutes = origValidMinutes
	})

	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	RedisEnabled = true
	RDB = client
	VerificationValidMinutes = 10

	const email = "ttl@hisilicon.com"
	RegisterVerificationCodeWithKey(email, "first-code", EmailVerificationPurpose)
	RegisterVerificationCodeWithKey(email, "second-code", EmailVerificationPurpose)

	// Rolling back first-code must not delete newer second-code.
	require.False(t, ConsumeCodeWithKey(email, "first-code", EmailVerificationPurpose))
	require.True(t, VerifyCodeWithKey(email, "second-code", EmailVerificationPurpose))

	// TTL expiration removes key.
	mr.FastForward(11 * time.Minute)
	require.False(t, VerifyCodeWithKey(email, "second-code", EmailVerificationPurpose))
	require.False(t, ConsumeCodeWithKey(email, "second-code", EmailVerificationPurpose))

	// Explicit DeleteKey works in Redis mode.
	RegisterVerificationCodeWithKey(email, "third-code", EmailVerificationPurpose)
	require.True(t, VerifyCodeWithKey(email, "third-code", EmailVerificationPurpose))
	DeleteKey(email, EmailVerificationPurpose)
	require.False(t, VerifyCodeWithKey(email, "third-code", EmailVerificationPurpose))
}
