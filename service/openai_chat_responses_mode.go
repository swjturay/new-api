package service

import (
	"sync"

	"github.com/MoeForge/moego/regexp"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
)

// Chat→Responses upgrade policy is host routing logic (it decides *whether*
// to convert, reading host settings), so it lives here, not in relayconvert.

var chatResponsesRegexCache sync.Map // map[string]*regexp.Regexp

func matchAnyModelPattern(patterns []string, model string) bool {
	if len(patterns) == 0 || model == "" {
		return false
	}
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		re, ok := chatResponsesRegexCache.Load(pattern)
		if !ok {
			compiled, err := regexp.Compile(pattern)
			if err != nil {
				// Treat invalid patterns as non-matching to avoid breaking runtime traffic.
				continue
			}
			re = compiled
			chatResponsesRegexCache.Store(pattern, re)
		}
		if re.(*regexp.Regexp).MatchString(model) {
			return true
		}
	}
	return false
}

func ShouldChatCompletionsUseResponsesPolicy(policy model_setting.ChatCompletionsToResponsesPolicy, channelID int, channelType int, model string) bool {
	if !policy.IsChannelEnabled(channelID, channelType) {
		return false
	}
	return matchAnyModelPattern(policy.ModelPatterns, model)
}

func ShouldChatCompletionsUseResponsesGlobal(channelID int, channelType int, model string) bool {
	return ShouldChatCompletionsUseResponsesPolicy(
		model_setting.GetGlobalSettings().ChatCompletionsToResponsesPolicy,
		channelID,
		channelType,
		model,
	)
}

// UsesResponsesUpstream is also called during request preparation, before the
// adaptor initializes ChannelMeta. Neither keepalive may commit a gated stream.
func UsesResponsesUpstream(c *gin.Context, info *relaycommon.RelayInfo) bool {
	native := info.RelayMode == relayconstant.RelayModeResponses
	if !native && info.RelayFormat != types.RelayFormatClaude && info.RelayFormat != types.RelayFormatOpenAI && info.RelayFormat != types.RelayFormatGemini {
		return false
	}
	other, _ := common.GetContextKeyType[dto.ChannelOtherSettings](c, constant.ContextKeyChannelOtherSetting)
	if route, ok := other.AdvancedCustom.MatchPathForModel(c.Request.URL.Path, info.OriginModelName); ok {
		if route.ConvertsToResponses() {
			return true
		}
		if !route.SupportsPassThroughBody() {
			return false
		}
		if route.PassThroughBodyEnabled {
			return native
		}
	}
	if native {
		return true
	}
	selected, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
	if selected.PassThroughBodyEnabled || model_setting.GetGlobalSettings().PassThroughRequestEnabled {
		return false
	}
	return ShouldChatCompletionsUseResponsesGlobal(c.GetInt("channel_id"), c.GetInt("channel_type"), info.OriginModelName)
}
