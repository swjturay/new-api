package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFinalizeRequestPolicyStripsEnableThinkingForOpenAIAndCPR(t *testing.T) {
	input := []byte(`{"model":"gpt-6.2-sol","enable_thinking":true,"input":"hello"}`)

	for _, tc := range []struct {
		name        string
		channelType int
		format      types.RelayFormat
		wantStrip   bool
	}{
		{"OpenAI chat", constant.ChannelTypeOpenAI, types.RelayFormatOpenAI, true},
		{"OpenAI responses", constant.ChannelTypeOpenAI, types.RelayFormatOpenAIResponses, true},
		{"Codex responses", constant.ChannelTypeCodex, types.RelayFormatOpenAIResponses, true},
		{"CPR AdvancedCustom responses", constant.ChannelTypeAdvancedCustom, types.RelayFormatOpenAIResponses, true},
		{"CPR AdvancedCustom chat", constant.ChannelTypeAdvancedCustom, types.RelayFormatOpenAI, true},
		{"Azure responses", constant.ChannelTypeAzure, types.RelayFormatOpenAIResponses, true},
		{"Ali keeps enable_thinking", constant.ChannelTypeAli, types.RelayFormatOpenAI, false},
		{"DeepSeek keeps enable_thinking", constant.ChannelTypeDeepSeek, types.RelayFormatOpenAI, false},
		{"Claude format keeps untouched", constant.ChannelTypeAdvancedCustom, types.RelayFormatClaude, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType: tc.channelType,
				},
				RelayFormat: tc.format,
			}
			out, err := finalizeRequestPolicy(info, input)
			require.NoError(t, err)
			if tc.wantStrip {
				assert.NotContains(t, string(out), "enable_thinking")
				assert.Contains(t, string(out), `"model":"gpt-6.2-sol"`)
				assert.Contains(t, string(out), `"input":"hello"`)
			} else {
				assert.Contains(t, string(out), `"enable_thinking":true`)
			}
		})
	}
}
