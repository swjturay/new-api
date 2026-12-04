package relay

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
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
func rewriteMultipartModel(storage common.BodyStorage, boundary, model string) ([]byte, error) {
	r, err := storage.NewReader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	reader := multipart.NewReader(r, boundary)
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if err = writer.SetBoundary(boundary); err != nil {
		return nil, err
	}
	if err := writer.WriteField("model", model); err != nil {
		return nil, err
	}
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if part.FormName() == "model" && part.FileName() == "" {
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
	mapped := info.IsModelMapped && info.UpstreamModelName != "" && info.RelayFormat != types.RelayFormatGemini
	route := info.AdvancedCustomRoute
	forceStore := route != nil && route.ForceStoreFalse && info.RelayFormat == types.RelayFormatOpenAIResponses
	var closer io.Closer = http.NoBody
	checkEffort := info.MaxReasoningEffort != "" && info.RequestedReasoningEffort != ""
	if mapped || forceStore || checkEffort {
		var data []byte
		var err error
		media, params, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
		if media == "multipart/form-data" {
			data, err = rewriteMultipartModel(storage, params["boundary"], info.UpstreamModelName)
		} else {
			data, err = storage.Bytes()
			if err == nil && mapped {
				data, err = ojson.SetBytes(data, "model", info.UpstreamModelName)
			}
			if err == nil {
				data, err = finalizeRequestPolicy(info, data)
			}
		}
		if err == nil {
			storage, err = common.CreateBodyStorage(data)
		}
		if err != nil {
			return nil, nil, types.NewError(fmt.Errorf("prepare pass-through request: %w", err), types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		closer = storage
	}
	if apiErr := requestplugin.PassThrough(c, info, storage); apiErr != nil {
		closer.Close()
		return nil, nil, apiErr
	}
	return common.NewReplayableBodyReader(storage), closer, nil
}
