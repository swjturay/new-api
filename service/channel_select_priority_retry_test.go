package service

import (
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createPriorityTestChannel(t *testing.T, db *gorm.DB, id int, group, modelName string, prio int64) {
	t.Helper()
	p := prio
	weight := uint(1)
	require.NoError(t, db.Create(&model.Channel{
		Id:       id,
		Type:     constant.ChannelTypeOpenAI,
		Key:      fmt.Sprintf("key-%d", id),
		Status:   common.ChannelStatusEnabled,
		Name:     fmt.Sprintf("ch-%d-p%d", id, prio),
		Weight:   &weight,
		Models:   modelName,
		Group:    group,
		Priority: &p,
	}).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     group,
		Model:     modelName,
		ChannelId: id,
		Enabled:   true,
		Priority:  &p,
		Weight:    weight,
	}).Error)
}

func TestExcludedChannelRetryStepsThroughEveryPriorityTier(t *testing.T) {
	for _, memCache := range []bool{true, false} {
		t.Run(fmt.Sprintf("memCache=%v", memCache), func(t *testing.T) {
			db := setupChannelSelectAutoGroupsTest(t)
			common.MemoryCacheEnabled = memCache
			common.RetryTimes = 2

			const group = "exp-8"
			const modelName = "gpt-6.3-astra"
			createPriorityTestChannel(t, db, 63, group, modelName, 20)
			createPriorityTestChannel(t, db, 51, group, modelName, 12)
			createPriorityTestChannel(t, db, 89, group, modelName, 1)
			if memCache {
				model.InitChannelCache()
			}

			gin.SetMode(gin.TestMode)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			common.SetContextKey(ctx, constant.ContextKeyUserGroup, group)

			retry := 0
			param := &RetryParam{
				Ctx:        ctx,
				TokenGroup: group,
				ModelName:  modelName,
				Retry:      &retry,
			}

			// Attempt 1: highest priority (p=20)
			ch1, _, err := CacheGetRandomSatisfiedChannel(param)
			require.NoError(t, err)
			require.NotNil(t, ch1)
			assert.Equal(t, 63, ch1.Id)

			// Simulate IsAccountCapacityUnavailable / 429 on #63:
			// exclude #63, skip extra priority step, and increment retry counter.
			param.ExcludeChannelIDs = []int{63}
			param.SkipPriorityStep()
			param.IncreaseRetry()

			// Attempt 2: MUST select p=12 (#51), NOT skip to p=1 (#89).
			ch2, _, err := CacheGetRandomSatisfiedChannel(param)
			require.NoError(t, err)
			require.NotNil(t, ch2)
			assert.Equal(t, 51, ch2.Id)

			// Simulate #51 also failing capacity unavailable -> MUST select p=1 (#89).
			param.ExcludeChannelIDs = []int{63, 51}
			param.SkipPriorityStep()
			param.IncreaseRetry()

			ch3, _, err := CacheGetRandomSatisfiedChannel(param)
			require.NoError(t, err)
			require.NotNil(t, ch3)
			assert.Equal(t, 89, ch3.Id)
		})
	}
}

func TestExcludedChannelThenGenericRetryDropsToNextTier(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	common.RetryTimes = 2

	const group = "exp-mixed"
	const modelName = "gpt-6.3-astra"
	createPriorityTestChannel(t, db, 63, group, modelName, 20)
	createPriorityTestChannel(t, db, 51, group, modelName, 12)
	createPriorityTestChannel(t, db, 89, group, modelName, 1)
	model.InitChannelCache()

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	retry := 0
	param := &RetryParam{Ctx: ctx, TokenGroup: group, ModelName: modelName, Retry: &retry}

	ch1, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	assert.Equal(t, 63, ch1.Id)

	// Attempt 1 fails with capacity unavailable (excluded + SkipPriorityStep + IncreaseRetry)
	param.ExcludeChannelIDs = []int{63}
	param.SkipPriorityStep()
	param.IncreaseRetry()

	ch2, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	assert.Equal(t, 51, ch2.Id)

	// Attempt 2 fails with generic 500 (no exclude, no SkipPriorityStep, only IncreaseRetry)
	param.IncreaseRetry()

	// Attempt 3 must step down from #51 (p=12) to #89 (p=1), not stick on #51.
	ch3, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	require.NotNil(t, ch3)
	assert.Equal(t, 89, ch3.Id)
}

func TestExcludedChannelRetryTriesSiblingAtSamePriorityFirst(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	common.RetryTimes = 2

	const group = "exp-sibling"
	const modelName = "gpt-6.3-astra"
	createPriorityTestChannel(t, db, 101, group, modelName, 20)
	createPriorityTestChannel(t, db, 102, group, modelName, 20)
	createPriorityTestChannel(t, db, 103, group, modelName, 12)
	createPriorityTestChannel(t, db, 104, group, modelName, 1)
	model.InitChannelCache()

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	retry := 0
	param := &RetryParam{Ctx: ctx, TokenGroup: group, ModelName: modelName, Retry: &retry}

	ch1, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	require.Contains(t, []int{101, 102}, ch1.Id)

	param.ExcludeChannelIDs = []int{ch1.Id}
	param.SkipPriorityStep()
	param.IncreaseRetry()

	// Sibling at p=20 should be tried before dropping to p=12.
	ch2, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	require.NotNil(t, ch2)
	assert.NotEqual(t, ch1.Id, ch2.Id)
	assert.Contains(t, []int{101, 102}, ch2.Id)

	param.ExcludeChannelIDs = []int{ch1.Id, ch2.Id}
	param.SkipPriorityStep()
	param.IncreaseRetry()

	ch3, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	require.NotNil(t, ch3)
	assert.Equal(t, 103, ch3.Id)
}

func TestCooldownFallbackDoesNotDoubleSkipOrJumpUpPriority(t *testing.T) {
	for _, memCache := range []bool{true, false} {
		t.Run(fmt.Sprintf("memCache=%v", memCache), func(t *testing.T) {
			db := setupChannelSelectAutoGroupsTest(t)
			common.MemoryCacheEnabled = memCache

			const group = "cooldown-4tier"
			const modelName = "gpt-6.3-astra"
			createPriorityTestChannel(t, db, 201, group, modelName, 20)
			createPriorityTestChannel(t, db, 202, group, modelName, 12)
			createPriorityTestChannel(t, db, 203, group, modelName, 6)
			createPriorityTestChannel(t, db, 204, group, modelName, 1)
			if memCache {
				model.InitChannelCache()
			}

			// Case A: p=20 and p=12 both cooling down, retry=1 -> must pick p=6 (not skip to p=1).
			clearCooldowns := func() {
				for _, id := range []int{201, 202, 203, 204} {
					channelCooldowns.Delete(id)
				}
			}
			clearCooldowns()
			t.Cleanup(clearCooldowns)
			SetChannelCooldown(201, time.Minute)
			SetChannelCooldown(202, time.Minute)

			gin.SetMode(gin.TestMode)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			retry := 1
			param := &RetryParam{Ctx: ctx, TokenGroup: group, ModelName: modelName, Retry: &retry}
			ch, _, err := CacheGetRandomSatisfiedChannel(param)
			require.NoError(t, err)
			require.NotNil(t, ch)
			assert.Equal(t, 203, ch.Id)

			// Case B: only p=12 cooling down (p=20 healthy), retry=1 -> must pick p=6 (not jump back up to p=20).
			clearCooldowns()
			SetChannelCooldown(202, time.Minute)
			ch, _, err = CacheGetRandomSatisfiedChannel(param)
			require.NoError(t, err)
			require.NotNil(t, ch)
			assert.Equal(t, 203, ch.Id)
		})
	}
}
