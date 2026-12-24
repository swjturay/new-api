package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReasoningEffortRankDisabledMatchesPersistent(t *testing.T) {
	assert.Equal(t, ReasoningEffortRank("persistent"), ReasoningEffortRank("disabled"))
	assert.Greater(t, ReasoningEffortRank("disabled"), ReasoningEffortRank("ultra"))
	assert.Equal(t, "xhigh", StricterReasoningCap("disabled", "xhigh"))
	assert.Equal(t, "xhigh", StricterReasoningCap("xhigh", "disabled"))
}
