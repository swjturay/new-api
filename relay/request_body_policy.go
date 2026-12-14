package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

func cappedEffort(requested, cap string) string {
	if cap != "" && ratio_setting.ReasoningEffortRank(requested) > ratio_setting.ReasoningEffortRank(cap) {
		return cap
	}
	return requested
}

// Apply the cap before conversion, while the client's effort is still in its own protocol.
func applyReasoningCap(info *relaycommon.RelayInfo, request dto.Request) error {
	passThrough := info.ShouldPassThroughRequestBody()
	if passThrough && info.Request != nil {
		// Compact requests retain additional client fields only in pass-through.
		request = info.Request
	}
	requested := relaycommon.ReasoningEffortFromRequest(request)
	effective := cappedEffort(requested, info.MaxReasoningEffort)
	info.RequestedReasoningEffort, info.EffectiveReasoningEffort = requested, effective
	if info.MaxReasoningEffort == "" {
		return nil
	}
	if effective != requested {
		info.ReasoningEffort = effective
	}
	if passThrough {
		return nil // Patch the original bytes at egress, preserving retry input.
	}
	switch r := request.(type) {
	case *dto.OpenAIResponsesRequest:
		if effective != requested {
			r.Reasoning.Effort = effective
		}
	case *dto.GeneralOpenAIRequest:
		r.ReasoningEffort = cappedEffort(r.ReasoningEffort, info.MaxReasoningEffort)
		nested := ojson.GetBytes(r.Reasoning, "effort")
		if effort := cappedEffort(nested.String(), info.MaxReasoningEffort); effort != nested.String() {
			var err error
			r.Reasoning, err = ojson.SetBytes(r.Reasoning, "effort", effort)
			return err
		}
	case *dto.ClaudeRequest:
		if effective != requested {
			var err error
			r.OutputConfig, err = ojson.SetBytes(r.OutputConfig, "effort", effective)
			return err
		}
	}
	return nil
}

func shouldStripEnableThinking(info *relaycommon.RelayInfo, format types.RelayFormat) bool {
	if info == nil {
		return false
	}
	if format != types.RelayFormatOpenAI &&
		format != types.RelayFormatOpenAIResponses &&
		format != types.RelayFormatOpenAIResponsesCompaction {
		return false
	}
	switch info.ChannelType {
	case constant.ChannelTypeOpenAI,
		constant.ChannelTypeAzure,
		constant.ChannelTypeCodex,
		constant.ChannelTypeSub2API,
		constant.ChannelTypeAdvancedCustom:
		return true
	}
	return false
}

// Enforce route and effort limits on the actual wire format, after converters,
// request plugins and parameter overrides have finished.
func finalizeRequestPolicy(info *relaycommon.RelayInfo, data []byte) ([]byte, error) {
	format := info.GetFinalRequestRelayFormat()
	var err error
	if route := info.AdvancedCustomRoute; route != nil && format == types.RelayFormatOpenAIResponses {
		if route.ForceStoreFalse {
			data, err = ojson.SetBytes(data, "store", false)
			if err != nil {
				return nil, err
			}
		}
		if route.ForceUpstreamStream && route.ConvertsToResponses() {
			data, err = ojson.SetBytes(data, "stream", true)
			if err != nil {
				return nil, err
			}
		}
	}
	if !info.ChannelOtherSettings.AllowServiceTier {
		data = relaycommon.StripServiceTier(data)
	}
	if shouldStripEnableThinking(info, format) {
		data = relaycommon.StripEnableThinking(data)
	}
	cap := info.MaxReasoningEffort
	if cap == "" {
		return data, nil
	}
	var paths []string
	switch format {
	case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		paths = []string{"reasoning.effort"}
	case types.RelayFormatOpenAI:
		paths = []string{"reasoning_effort", "reasoning.effort"}
	case types.RelayFormatClaude:
		paths = []string{"output_config.effort"}
	}
	recorded := false
	for _, path := range paths {
		value := ojson.GetBytes(data, path)
		if value.Type != ojson.String || value.String() == "" {
			continue
		}
		requested := value.String()
		effective := cappedEffort(requested, cap)
		if !recorded {
			if info.RequestedReasoningEffort == "" {
				info.RequestedReasoningEffort = requested
			}
			info.EffectiveReasoningEffort = effective
			recorded = true
		}
		if requested != effective {
			data, err = ojson.SetBytes(data, path, effective)
			if err != nil {
				return nil, err
			}
			info.ReasoningEffort = effective
		}
	}
	return data, nil
}

// A mapped multipart edit retains the boundary, file parts, and extension fields.
func rewriteMultipartBody(storage common.BodyStorage, boundary, model string, stripTier bool) ([]byte, error) {
	r, err := storage.NewReader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	reader := multipart.NewReader(r, boundary)
	// Most uploads have no tier field. Keep their original storage and bytes.
	if model == "" {
		for {
			part, err := reader.NextRawPart()
			if err == io.EOF {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			if part.FormName() == "service_tier" && part.FileName() == "" {
				break
			}
		}
		replay, err := storage.NewReader()
		if err != nil {
			return nil, err
		}
		defer replay.Close()
		reader = multipart.NewReader(replay, boundary)
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if err = writer.SetBoundary(boundary); err != nil {
		return nil, err
	}
	if model != "" {
		if err := writer.WriteField("model", model); err != nil {
			return nil, err
		}
	}
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if part.FileName() == "" && ((model != "" && part.FormName() == "model") || (stripTier && part.FormName() == "service_tier")) {
			continue
		}
		dst, err := writer.CreatePart(part.Header)
		if err != nil {
			return nil, err
		}
		if _, err = io.Copy(dst, part); err != nil {
			return nil, err
		}
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// The incoming storage remains available to retries. Egress plugins inspect the
// patched bytes when this attempt needs a distinct upstream body.
func passThroughBody(c *gin.Context, info *relaycommon.RelayInfo, storage common.BodyStorage) (common.ReplayableBody, io.Closer, *types.NewAPIError) {
	mapped := info.IsModelMapped && info.UpstreamModelName != "" && info.RelayFormat != types.RelayFormatGemini && info.RelayFormat != types.RelayFormatRerank
	route := info.AdvancedCustomRoute
	forceStore := route != nil && route.ForceStoreFalse && info.RelayFormat == types.RelayFormatOpenAIResponses
	var closer io.Closer = http.NoBody
	checkEffort := info.MaxReasoningEffort != "" && info.RequestedReasoningEffort != ""
	media, params, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	var data []byte
	var err error
	stripTier := !info.ChannelOtherSettings.AllowServiceTier
	multipartBody := media == "multipart/form-data" && params["boundary"] != ""
	if multipartBody {
		model := ""
		if mapped {
			model = info.UpstreamModelName
		}
		if mapped || stripTier {
			data, err = rewriteMultipartBody(storage, params["boundary"], model, stripTier)
		}
	} else {
		needsBody := mapped || forceStore || checkEffort
		if stripTier && !needsBody && storage.IsDisk() {
			var fields []ojson.Result
			fields, err = common.ReadBodyJSONFields(storage, "service_tier")
			needsBody = err == nil && fields[0].Exists()
		} else {
			needsBody = needsBody || stripTier
		}
		var saltedSessionID string
		var saltBodyKey bool
		if err == nil && info.RelayFormat == types.RelayFormatOpenAIResponses && !info.IsChannelTest {
			saltedSessionID, saltBodyKey, err = resolvePassThroughOpenAISessionSalt(c, info, storage)
			if err == nil && saltedSessionID != "" && saltBodyKey {
				needsBody = true
			}
		}
		stripEncrypted := info.RelayFormat == types.RelayFormatOpenAIResponses && shouldStripResponsesEncryptedContent(c)
		if stripEncrypted {
			needsBody = true
		}
		if needsBody && err == nil {
			var original []byte
			original, err = storage.Bytes()
			data = original
			if err == nil && mapped {
				data, err = ojson.SetBytes(data, "model", info.UpstreamModelName)
			}
			if err == nil {
				data, err = finalizeRequestPolicy(info, data)
			}
			if err == nil && saltedSessionID != "" && saltBodyKey {
				data, err = ojson.SetBytes(data, "prompt_cache_key", saltedSessionID)
			}
			stripped := false
			if err == nil && stripEncrypted {
				data, stripped, err = stripResponsesEncryptedContent(c, data)
			}
			if !mapped && !forceStore && !checkEffort && !(saltedSessionID != "" && saltBodyKey) && !stripped && len(data) == len(original) {
				data = nil
			}
		}
	}
	if err == nil && data != nil {
		storage, err = common.CreateBodyStorage(data)
		closer = storage
	}
	if err != nil {
		return nil, nil, types.NewError(fmt.Errorf("prepare pass-through request: %w", err), types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	info.ApplyBillingServiceTier(c, !stripTier)
	if apiErr := requestplugin.PassThrough(c, info, storage); apiErr != nil {
		closer.Close()
		return nil, nil, apiErr
	}
	return common.NewReplayableBodyReader(storage), closer, nil
}

var openAISessionFallbackHeaders = []string{
	"session_id",
	"session-id",
	"conversation_id",
	"conversation-id",
	"thread-id",
	"X-Session-Id",
	"X-Session-Affinity",
	"X-Conversation-Id",
	"X-Claude-Code-Session-Id",
	"X-OpenCode-Session",
}

func extractIncomingOpenAISessionHeader(c *gin.Context, info *relaycommon.RelayInfo) string {
	if c != nil && c.Request != nil {
		for _, name := range openAISessionFallbackHeaders {
			if val := strings.TrimSpace(c.Request.Header.Get(name)); val != "" {
				return val
			}
		}
	}
	if info != nil && len(info.RequestHeaders) > 0 {
		for _, name := range openAISessionFallbackHeaders {
			for k, v := range info.RequestHeaders {
				if strings.EqualFold(strings.TrimSpace(k), name) {
					if val := strings.TrimSpace(v); val != "" {
						return val
					}
				}
			}
		}
	}
	return ""
}

func isStatelessOpenAISession(c *gin.Context, previousResponseID string) bool {
	if strings.TrimSpace(previousResponseID) != "" {
		return false
	}
	if c == nil {
		return true
	}
	if common.GetContextKeyString(c, constant.ContextKeyPreviousResponseID) != "" {
		return false
	}
	return common.GetContextKeyInt(c, constant.ContextKeyResponsesBoundChannel) == 0
}

func resolvePassThroughOpenAISessionSalt(c *gin.Context, info *relaycommon.RelayInfo, storage common.BodyStorage) (salted string, saltBodyKey bool, err error) {
	if info == nil || info.IsChannelTest {
		return "", false, nil
	}
	var cacheKey, prevID string
	if storage != nil {
		fields, readErr := common.ReadBodyJSONFields(storage, "prompt_cache_key", "previous_response_id")
		if readErr != nil {
			return "", false, readErr
		}
		if len(fields) >= 1 && fields[0].Type == ojson.String {
			cacheKey = strings.TrimSpace(fields[0].String())
		}
		if len(fields) >= 2 && fields[1].Type == ojson.String {
			prevID = strings.TrimSpace(fields[1].String())
		}
	}
	if !isStatelessOpenAISession(c, prevID) {
		if c != nil {
			common.SetContextKey(c, constant.ContextKeyOpenAISessionSalted, "")
		}
		return "", false, nil
	}
	rawSeed := cacheKey
	hasBodyKey := cacheKey != ""
	if rawSeed == "" {
		rawSeed = extractIncomingOpenAISessionHeader(c, info)
	}
	if rawSeed == "" {
		return "", false, nil
	}
	effective, rotated := service.ResolveSaltedOpenAISessionID(c, service.OpenAISessionTenantScope(info), rawSeed)
	if !rotated {
		return "", false, nil
	}
	return effective, hasBodyKey, nil
}

func applyOpenAISessionOverloadSalting(c *gin.Context, info *relaycommon.RelayInfo, data []byte) ([]byte, error) {
	if info == nil || info.IsChannelTest || info.GetFinalRequestRelayFormat() != types.RelayFormatOpenAIResponses {
		return data, nil
	}
	prevID := ""
	if v := ojson.GetBytes(data, "previous_response_id"); v.Type == ojson.String {
		prevID = strings.TrimSpace(v.String())
	}
	if !isStatelessOpenAISession(c, prevID) {
		if c != nil {
			common.SetContextKey(c, constant.ContextKeyOpenAISessionSalted, "")
		}
		return data, nil
	}
	cacheKey := ""
	if v := ojson.GetBytes(data, "prompt_cache_key"); v.Type == ojson.String {
		cacheKey = strings.TrimSpace(v.String())
	}
	// If already salted on this attempt (e.g., by cross-protocol converter), stay idempotent.
	if c != nil {
		if existingSalted := common.GetContextKeyString(c, constant.ContextKeyOpenAISessionSalted); existingSalted != "" && cacheKey == existingSalted {
			return data, nil
		}
	}
	rawSeed := cacheKey
	hasBodyKey := cacheKey != ""
	if rawSeed == "" {
		rawSeed = extractIncomingOpenAISessionHeader(c, info)
	}
	if rawSeed == "" {
		return data, nil
	}
	effective, rotated := service.ResolveSaltedOpenAISessionID(c, service.OpenAISessionTenantScope(info), rawSeed)
	if !rotated || !hasBodyKey {
		return data, nil
	}
	return ojson.SetBytes(data, "prompt_cache_key", effective)
}

func shouldStripResponsesEncryptedContent(c *gin.Context) bool {
	return c != nil &&
		common.GetContextKeyBool(c, constant.ContextKeyStripEncryptedContent) &&
		!common.GetContextKeyBool(c, constant.ContextKeyEncryptedContentFallback)
}

func isStrippableReasoningInputItem(item []byte) bool {
	if !strings.EqualFold(strings.TrimSpace(ojson.GetBytes(item, "type").String()), "reasoning") {
		return false
	}
	if enc := ojson.GetBytes(item, "encrypted_content"); enc.Exists() && enc.Type != ojson.Null && strings.TrimSpace(enc.String()) != "" {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(ojson.GetBytes(item, "id").String()), "rs_")
}

func HasStrippableResponsesEncryptedContent(c *gin.Context) bool {
	if c == nil {
		return false
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil || storage == nil {
		return false
	}
	data, err := storage.Bytes()
	if err != nil || len(data) == 0 {
		return false
	}
	input := ojson.GetBytes(data, "input")
	if !input.IsArray() {
		return false
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(input.Raw), &items); err != nil {
		return false
	}
	for _, item := range items {
		if isStrippableReasoningInputItem(item) {
			return true
		}
	}
	return false
}

func stripResponsesEncryptedContent(c *gin.Context, data []byte) ([]byte, bool, error) {
	input := ojson.GetBytes(data, "input")
	if !input.IsArray() {
		return data, false, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(input.Raw), &items); err != nil {
		return data, false, nil
	}
	kept := make([]json.RawMessage, 0, len(items))
	removed := 0
	for _, item := range items {
		if isStrippableReasoningInputItem(item) {
			removed++
			continue
		}
		kept = append(kept, item)
	}
	if removed == 0 {
		return data, false, nil
	}
	filtered, err := json.Marshal(kept)
	if err != nil {
		return data, false, err
	}
	patched, err := ojson.SetRawBytes(data, "input", filtered)
	if err != nil {
		return data, false, err
	}
	if c != nil {
		logger.LogWarn(c, common.LogText("stripped %d reasoning item(s) with encrypted_content from responses input for retry", removed))
	}
	return patched, true, nil
}
