package service

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func GetChannelConstraints(c *gin.Context) *dto.ChannelConstraints {
	if c == nil {
		return &dto.ChannelConstraints{}
	}
	if existing, ok := common.GetContextKeyType[*dto.ChannelConstraints](c, constant.ContextKeyChannelConstraints); ok && existing != nil {
		return existing
	}
	constraints := &dto.ChannelConstraints{}
	common.SetContextKey(c, constant.ContextKeyChannelConstraints, constraints)
	return constraints
}

func AppendTaskPluginIdentityFilter(c *gin.Context, pluginKey string) {
	if c == nil {
		return
	}
	channelTypes, pluginKeys := pinnedTaskPluginIdentities(c, pluginKey)
	filter := dto.ChannelFilter{
		Kind:                   dto.FilterTaskPluginIdentity,
		TaskPluginKey:          pluginKey,
		TaskPluginChannelTypes: channelTypes,
		TaskPluginKeys:         pluginKeys,
	}
	if c.Request != nil && c.Request.URL != nil {
		// An ordinary request may run on a plugin channel whose relay routes serve its path.
		filter.RequestPath = c.Request.URL.Path
	}
	GetChannelConstraints(c).AddFilter(filter)
}

type RetryParam struct {
	Ctx               *gin.Context
	TokenGroup        string
	ModelName         string
	RequestPath       string
	Retry             *int
	resetNextTry      bool
	priorityOffset    int
	ExcludeChannelIDs []int
}

func (p *RetryParam) GetRetry() int {
	if p.Retry == nil {
		return 0
	}
	return *p.Retry
}

func (p *RetryParam) SetRetry(retry int) {
	p.Retry = &retry
}

func (p *RetryParam) IncreaseRetry() {
	if p.resetNextTry {
		p.resetNextTry = false
		return
	}
	if p.Retry == nil {
		p.Retry = new(int)
	}
	*p.Retry++
}

func (p *RetryParam) ResetRetryNextTry() {
	p.resetNextTry = true
}

// SkipPriorityStep records that the current retry already excluded its failed
// channel via ExcludeChannelIDs, so the next IncreaseRetry bounds total retries
// without also shifting down an extra priority tier in the already-filtered list.
func (p *RetryParam) SkipPriorityStep() {
	p.priorityOffset++
}

// CacheGetRandomSatisfiedChannel tries to get a random channel that satisfies the requirements.
// 尝试获取一个满足要求的随机渠道。
//
// For "auto" tokenGroup with cross-group Retry enabled:
// 对于启用了跨分组重试的 "auto" tokenGroup：
//
//   - Each group will exhaust all its priorities before moving to the next group.
//     每个分组会用完所有优先级后才会切换到下一个分组。
//
//   - Uses ContextKeyAutoGroupIndex to track current group index.
//     使用 ContextKeyAutoGroupIndex 跟踪当前分组索引。
//
//   - Uses ContextKeyAutoGroupRetryIndex to track the global Retry count when current group started.
//     使用 ContextKeyAutoGroupRetryIndex 跟踪当前分组开始时的全局重试次数。
//
//   - priorityRetry = Retry - startRetryIndex, represents the priority level within current group.
//     priorityRetry = Retry - startRetryIndex，表示当前分组内的优先级级别。
//
//   - When GetRandomSatisfiedChannel returns nil (priorities exhausted), moves to next group.
//     当 GetRandomSatisfiedChannel 返回 nil（优先级用完）时，切换到下一个分组。
//
// Example flow (2 groups, each with 2 priorities, RetryTimes=3):
// 示例流程（2个分组，每个有2个优先级，RetryTimes=3）：
//
//	Retry=0: GroupA, priority0 (startRetryIndex=0, priorityRetry=0)
//	         分组A, 优先级0
//
//	Retry=1: GroupA, priority1 (startRetryIndex=0, priorityRetry=1)
//	         分组A, 优先级1
//
//	Retry=2: GroupA exhausted → GroupB, priority0 (startRetryIndex=2, priorityRetry=0)
//	         分组A用完 → 分组B, 优先级0
//
//	Retry=3: GroupB, priority1 (startRetryIndex=2, priorityRetry=1)
//	         分组B, 优先级1
func CacheGetRandomSatisfiedChannel(param *RetryParam) (*model.Channel, string, error) {
	filters := GetChannelConstraints(param.Ctx).Filters
	if len(param.ExcludeChannelIDs) > 0 {
		filters = append(slices.Clip(filters), dto.ExcludeChannels(param.ExcludeChannelIDs))
	}
	priority := max(0, param.GetRetry()-param.Ctx.GetInt(ginKeyChannelAffinityRetryOffset)-param.priorityOffset)
	if param.TokenGroup != "auto" {
		channel, _, err := selectHealthyChannel([]string{param.TokenGroup}, param.ModelName, priority, filters)
		return channel, param.TokenGroup, err
	}

	groups := GetRequestAutoGroups(param.Ctx, common.GetContextKeyString(param.Ctx, constant.ContextKeyUserGroup))
	if len(groups) == 0 {
		return nil, param.TokenGroup, errors.New("auto groups is not enabled")
	}
	start := common.GetContextKeyInt(param.Ctx, constant.ContextKeyAutoGroupIndex)
	start = min(max(0, start), len(groups))
	allowed := groups[start:]
	if selected := common.GetContextKeyString(param.Ctx, constant.ContextKeyAutoGroup); selected != "" && !common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry) {
		idx := slices.Index(groups, selected)
		if idx < 0 {
			return nil, selected, nil
		}
		start = min(start, idx)
		allowed = groups[start : idx+1]
	}
	channel, offset, err := selectHealthyChannel(allowed, param.ModelName, priority, filters)
	index := start + offset
	if offset > 0 {
		// A later group starts at its highest priority without the previous affinity offset.
		param.SetRetry(0)
		param.priorityOffset = 0
		param.Ctx.Set(ginKeyChannelAffinityRetryOffset, 0)
		common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex, 0)
	}
	common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, index)
	if channel == nil {
		return nil, param.TokenGroup, err
	}
	group := groups[index]
	common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, group)
	if common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry) && param.GetRetry() >= common.RetryTimes {
		common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, index+1)
		param.SetRetry(0)
		param.priorityOffset = 0
		param.ResetRetryNextTry()
		param.Ctx.Set(ginKeyChannelAffinityRetryOffset, 0)
	}
	return channel, group, nil
}

// Keep the first eligible cooled channel as a last resort across all allowed
// groups. Each selection still uses the model selector's priorities and weights.
func selectHealthyChannel(groups []string, modelName string, priority int, filters []dto.ChannelFilter) (*model.Channel, int, error) {
	var fallback *model.Channel
	var fallbackIndex int
	var lookupErr error
	var healthyFilters []dto.ChannelFilter
	for i, group := range groups {
		if i > 0 {
			priority = 0
		}
		candidate, err := model.GetRandomSatisfiedChannel(group, modelName, priority, filters)
		if err != nil {
			lookupErr = err
			continue
		}
		if candidate == nil {
			continue
		}
		if !channelCoolingDown(candidate.Id) {
			return candidate, i, nil
		}
		if fallback == nil {
			fallback, fallbackIndex = candidate, i
			healthyFilters = append(slices.Clip(filters), dto.ExcludeChannels(CoolingDownChannelIDs()))
		}
		// Pick the highest-priority healthy channel at or below the cooling
		// candidate's tier without re-applying priority > 0 after removing
		// cooling-down tiers (which would skip healthy intermediate tiers).
		groupHealthyFilters := append(slices.Clip(healthyFilters), dto.MaxPriority(candidate.GetPriority()))
		healthy, err := model.GetRandomSatisfiedChannel(group, modelName, 0, groupHealthyFilters)
		if err != nil {
			lookupErr = err
			continue
		}
		if healthy != nil {
			return healthy, i, nil
		}
	}
	if fallback != nil {
		return fallback, fallbackIndex, nil
	}
	return nil, len(groups), lookupErr
}

func channelCoolingDown(id int) bool {
	return IsChannelCoolingDown(id)
}

func pinnedTaskPluginIdentities(c *gin.Context, expected string) ([]int, []string) {
	if c == nil || expected == "" {
		return nil, nil
	}
	// A shared host endpoint and a native route several plugins declare both
	// admit a channel of any candidate.
	var generation *jsplugin.RoutingGeneration
	var candidates []*jsplugin.LoadedPlugin
	if value, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint); exists {
		if pinned, ok := value.(jsplugin.PinnedEndpoint); ok && len(pinned.Candidates) > 1 {
			generation = pinned.Generation
			for _, candidate := range pinned.Candidates {
				candidates = append(candidates, candidate.Plugin)
			}
		}
	} else if value, exists := c.Get(jsplugin.ContextKeyPinnedRoute); exists {
		if pinned, ok := value.(jsplugin.PinnedRoute); ok && len(pinned.Candidates) > 1 {
			generation = pinned.Generation
			for _, candidate := range pinned.Candidates {
				candidates = append(candidates, candidate.Plugin)
			}
		}
	}
	if generation != nil {
		expectedFound := false
		channelTypes := make([]int, 0, len(candidates))
		pluginKeys := make([]string, 0, len(candidates))
		seen := make(map[int]struct{}, len(candidates))
		for _, candidate := range candidates {
			if candidate == nil {
				continue
			}
			if candidate.Meta.Key == expected {
				expectedFound = true
			}
			pluginKeys = append(pluginKeys, candidate.Meta.Key)
			for _, channelType := range candidate.Meta.ChannelTypes {
				if _, duplicate := seen[channelType]; duplicate {
					continue
				}
				seen[channelType] = struct{}{}
				channelTypes = append(channelTypes, channelType)
			}
		}
		if expectedFound {
			return channelTypes, pluginKeys
		}
	}
	value, exists := c.Get(jsplugin.ContextKeyPinnedPlugin)
	pinned, ok := value.(jsplugin.PinnedPlugin)
	if !exists || !ok || pinned.Generation == nil || pinned.Plugin == nil || pinned.Plugin.Meta.Key != expected {
		return nil, nil
	}
	channelTypes := make([]int, 0, len(pinned.Plugin.Meta.ChannelTypes))
	for _, channelType := range pinned.Plugin.Meta.ChannelTypes {
		if channelType == 0 || channelType == constant.ChannelTypeTaskPlugin {
			continue
		}
		channelTypes = append(channelTypes, channelType)
	}
	return channelTypes, []string{expected}
}

// ChannelSelectError explains why SelectChannelForRequest found no channel.
// Callers render it for their transport: the HTTP distributor localizes
// MessageID with its own helpers and the Responses WebSocket relay wraps it in
// a NewAPIError. Message is set instead of MessageID when the text is a fixed
// error code that clients match on.
type ChannelSelectError struct {
	StatusCode int
	Code       types.ErrorCode
	MessageID  string
	Params     map[string]any
	Message    string
	// FilterKind and Channel identify a candidate rejected by request filters.
	FilterKind dto.ChannelFilterKind
	Channel    *model.Channel
	// NoAvailableChannel lets the distributor log any plugins claiming the model.
	NoAvailableChannel bool
}

// eligibleChannelGroup applies the same ability check to affinity and Responses pins.
func eligibleChannelGroup(c *gin.Context, usingGroup, modelName string, channelID int) (string, bool) {
	groups := []string{usingGroup}
	if usingGroup == "auto" {
		groups = GetRequestAutoGroups(c, common.GetContextKeyString(c, constant.ContextKeyUserGroup))
	}
	for _, group := range groups {
		if model.IsChannelEnabledForGroupModel(group, modelName, channelID) {
			if usingGroup == "auto" {
				common.SetContextKey(c, constant.ContextKeyAutoGroup, group)
			}
			return group, true
		}
	}
	return "", false
}

// SelectChannelForRequest resolves the channel for one attempt with the rules
// shared by the HTTP distributor and the Responses WebSocket relay: a pinned
// channel wins, then session affinity (first attempt only), then a random
// eligible channel; every candidate must satisfy the request's channel
// filters. The group the channel was chosen from is returned for auto-group
// callers. The caller still applies SetupContextForSelectedChannel.
func SelectChannelForRequest(c *gin.Context, modelName string, retry *RetryParam) (*model.Channel, string, *ChannelSelectError) {
	constraints := GetChannelConstraints(c)
	boundID := common.GetContextKeyInt(c, constant.ContextKeyResponsesBoundChannel)
	if pin, found, overridden := constraints.ResolvedPin(); found {
		if boundID > 0 && boundID != pin.ChannelId {
			return nil, "", &ChannelSelectError{StatusCode: http.StatusForbidden, MessageID: i18n.MsgRelayResponseChannelUnavailable}
		}
		for _, lost := range overridden {
			logger.LogWarn(c, common.LogText(
				"channel pin overridden: winning_source=%s winning_channel_id=%d overridden_source=%s overridden_channel_id=%d",
				pin.Source, pin.ChannelId, lost.Source, lost.ChannelId,
			))
		}
		channel, err := model.CacheGetChannel(pin.ChannelId)
		if err != nil {
			return nil, "", pinnedChannelUnavailable(pin, http.StatusBadRequest, i18n.MsgDistributorInvalidChannelId)
		}
		if channel.Status != common.ChannelStatusEnabled {
			return nil, "", pinnedChannelUnavailable(pin, http.StatusForbidden, i18n.MsgDistributorChannelDisabled)
		}
		if ok, kind := model.ChannelSatisfiesFilters(channel, modelName, constraints.Filters); !ok {
			return nil, "", &ChannelSelectError{
				StatusCode: http.StatusBadRequest, Code: types.ErrorCode(kind), MessageID: i18n.MsgDistributorNoAvailableChannel,
				Params:     map[string]any{"Group": common.GetContextKeyString(c, constant.ContextKeyUsingGroup), "Model": modelName},
				FilterKind: kind, Channel: channel,
			}
		}
		if boundID > 0 {
			if group, ok := eligibleChannelGroup(c, retry.TokenGroup, modelName, channel.Id); ok {
				return channel, group, nil
			}
			return nil, "", &ChannelSelectError{StatusCode: http.StatusServiceUnavailable, MessageID: i18n.MsgRelayResponseChannelUnavailable}
		}
		return channel, "", nil
	}

	usingGroup := retry.TokenGroup
	affinityHasLiveBinding := false
	if retry.GetRetry() == 0 {
		preferredChannelID, found := GetPreferredChannelByAffinity(c, modelName, usingGroup)
		if boundID > 0 {
			preferredChannelID, found = boundID, true
		}
		if found && boundID == 0 {
			affinityHasLiveBinding = true
		}
		if found && (boundID > 0 || RequestPolicy(c).SessionMode == "strict" || !channelCoolingDown(preferredChannelID)) {
			preferred, err := model.CacheGetChannel(preferredChannelID)
			if err == nil && preferred != nil && preferred.Status == common.ChannelStatusEnabled {
				if ok, _ := model.ChannelSatisfiesFilters(preferred, modelName, constraints.Filters); ok {
					if group, enabled := eligibleChannelGroup(c, usingGroup, modelName, preferred.Id); enabled {
						if boundID == 0 {
							MarkChannelAffinityUsed(c, group, preferred.Id)
						}
						return preferred, group, nil
					}
				}
			}
			if boundID > 0 {
				return nil, "", &ChannelSelectError{StatusCode: http.StatusServiceUnavailable, MessageID: i18n.MsgRelayResponseChannelUnavailable}
			}
			if !ShouldKeepChannelAffinityOnChannelDisabled() {
				ClearCurrentChannelAffinityCache(c)
				affinityHasLiveBinding = false
			}
			if RequestPolicy(c).SessionMode == "strict" {
				return nil, "", &ChannelSelectError{StatusCode: http.StatusServiceUnavailable, Message: "strict_session_binding_unavailable"}
			}
		}
	}

	var configured bool
	channel, selectGroup, err := CacheGetRandomSatisfiedChannel(retry)
	if channel == nil && err == nil {
		groups := []string{usingGroup}
		if usingGroup == "auto" {
			groups = GetRequestAutoGroups(c, common.GetContextKeyString(c, constant.ContextKeyUserGroup))
		}
		configured, err = model.IsModelConfiguredForGroups(groups, modelName)
	}
	if err != nil {
		showGroup := usingGroup
		if usingGroup == "auto" {
			showGroup = fmt.Sprintf("auto(%s)", selectGroup)
		}
		return nil, selectGroup, &ChannelSelectError{
			StatusCode: http.StatusServiceUnavailable, Code: types.ErrorCodeModelNotFound, MessageID: i18n.MsgDistributorGetChannelFailed,
			Params: map[string]any{"Group": showGroup, "Model": modelName, "Error": err.Error()},
		}
	}
	if channel == nil {
		status, messageID := http.StatusNotFound, i18n.MsgDistributorModelNotFound
		if configured {
			status, messageID = http.StatusServiceUnavailable, i18n.MsgDistributorNoAvailableChannel
		}
		return nil, selectGroup, &ChannelSelectError{
			StatusCode: status, Code: types.ErrorCodeModelNotFound, MessageID: messageID,
			Params: map[string]any{"Group": usingGroup, "Model": modelName}, NoAvailableChannel: true,
		}
	}
	if ok, kind := model.ChannelSatisfiesFilters(channel, modelName, constraints.Filters); !ok {
		return nil, selectGroup, &ChannelSelectError{
			StatusCode: http.StatusServiceUnavailable, Code: types.ErrorCodeModelNotFound, MessageID: i18n.MsgDistributorNoAvailableChannel,
			Params:     map[string]any{"Group": common.GetContextKeyString(c, constant.ContextKeyUsingGroup), "Model": modelName},
			FilterKind: kind, Channel: channel, NoAvailableChannel: true,
		}
	}
	if retry.GetRetry() == 0 && boundID == 0 && !affinityHasLiveBinding {
		if winnerID, reservedBySelf, ok := ReserveChannelAffinity(c, channel.Id); ok && !reservedBySelf && winnerID != channel.Id {
			if RequestPolicy(c).SessionMode == "strict" || !channelCoolingDown(winnerID) {
				winner, err := model.CacheGetChannel(winnerID)
				if err == nil && winner != nil && winner.Status == common.ChannelStatusEnabled {
					if ok, _ := model.ChannelSatisfiesFilters(winner, modelName, constraints.Filters); ok {
						if group, enabled := eligibleChannelGroup(c, usingGroup, modelName, winner.Id); enabled {
							MarkChannelAffinityUsed(c, group, winner.Id)
							return winner, group, nil
						}
					}
					// The winning channel is healthy and enabled, just incompatible with
					// this request's model or filters. Keep the local fallback without
					// overwriting the active session binding on completion.
					MarkChannelAffinitySkipRecord(c)
				}
			}
		}
	}
	return channel, selectGroup, nil
}

// Origin-task pins report a fixed code so task polling can tell a retired
// channel from a malformed request.
func pinnedChannelUnavailable(pin dto.ChannelPin, statusCode int, messageID string) *ChannelSelectError {
	if pin.Source == dto.PinSourceOriginTask {
		return &ChannelSelectError{StatusCode: http.StatusBadRequest, Code: "origin_task_channel_disabled", Message: "origin_task_channel_disabled"}
	}
	return &ChannelSelectError{StatusCode: statusCode, MessageID: messageID}
}

// AppendUsedChannel records an attempted channel in the request's channel
// trail, which the retry log and the consume log's admin_info both read.
func AppendUsedChannel(c *gin.Context, channelID int) {
	c.Set("use_channel", append(c.GetStringSlice("use_channel"), fmt.Sprintf("%d", channelID)))
}
