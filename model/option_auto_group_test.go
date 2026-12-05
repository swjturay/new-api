package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateOptionValueRejectsInvalidMaxTokenAutoGroups(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "invalid"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, validateOptionValue("MaxTokenAutoGroups", value))
		})
	}
	require.NoError(t, validateOptionValue("MaxTokenAutoGroups", "999999"))
}

func TestValidateOptionValueRejectsSystemTaskRetentionBelowOneDay(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "invalid"} {
		t.Run(value, func(t *testing.T) {
			assert.Error(t, validateOptionValue("system_task_setting.retention_days", value))
		})
	}
	require.NoError(t, validateOptionValue("system_task_setting.retention_days", "1"))
	require.NoError(t, validateOptionValue("system_task_setting.retention_days", "30"))
}

func TestRegistrationSubscriptionOptionRejectsMalformedBulkUpdates(t *testing.T) {
	key := setting.RegisterSubscriptionPlansOption
	for _, raw := range []string{"null", "{}", "[0]", "[9007199254740992]", "[-1]", "[null]", "[1.5]", `["1"]`, "["} {
		require.ErrorContains(t, UpdateOptionsBulk(map[string]string{key: raw}), "JSON array of positive integers")
	}
}

func TestRegistrationSubscriptionOptionSnapshot(t *testing.T) {
	key := setting.RegisterSubscriptionPlansOption
	previous := setting.GetDefaultRegisterSubscriptionPlanIDs()
	common.OptionMapRWMutex.Lock()
	oldMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		setting.SetDefaultRegisterSubscriptionPlanIDs(previous)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = oldMap
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, updateOptionMap(key, "[2, 1, 2]"))
	snapshot := setting.GetDefaultRegisterSubscriptionPlanIDs()
	require.Equal(t, []int{1, 2}, snapshot)
	snapshot[0] = 9
	require.Error(t, updateOptionMap(key, "[0]"))
	assert.Equal(t, "[1,2]", common.OptionMap[key])
	assert.Equal(t, []int{1, 2}, setting.GetDefaultRegisterSubscriptionPlanIDs())
}
