package openai

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

func OaiResponsesHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	// read response body
	var responsesResponse dto.OpenAIResponsesResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	err = common.Unmarshal(responseBody, &responsesResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	if oaiError := responsesResponse.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return nil, types.WithOpenAIError(*oaiError, resp.StatusCode)
	}

	info.ObserveResponseModel(responsesResponse.Model)
	responseBody = rewriteSGLangResponsesCreatedAt(info, responseBody, "created_at", responsesResponse.CreatedAt)

	// 写入新的 response body
	if responsesResponse.Error == nil && string(responsesResponse.Status) != `"failed"` {
		service.RecordResponsesBinding(c, responsesResponse.ID)
	}
	service.IOCopyBytesGracefully(c, resp, responseBody)

	// compute usage
	usage := &dto.Usage{}
	service.ApplyResponsesUsage(usage, responsesResponse.Usage)
	// Count actual tool invocations from Output (not tool declarations).
	for _, output := range responsesResponse.Output {
		switch output.Type {
		case dto.BuildInCallWebSearchCall:
			info.CountBillableToolCall(dto.BuildInCallWebSearchCall, "")
		case dto.BuildInCallFileSearchCall:
			info.CountBillableToolCall(dto.BuildInCallFileSearchCall, "")
		case dto.BuildInCallFunctionCall:
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, output.Name)
		}
	}
	info.ApplyVendorToolUsage(responseBody)

	imageCounter := &relaycommon.ImageGenerationCallCounter{}
	for i := range responsesResponse.Output {
		imageCounter.Observe(&responsesResponse.Output[i], &i)
	}
	imageCounter.Commit(info)

	return usage, nil
}

func OaiResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, common.LogText("invalid response or response body"))
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)

	accumulator := service.NewResponsesUsageAccumulator(info)

	var responseID string
	failure := scanResponses(c, resp, info, directResponsesSSE, func(frame, data string, sr *helper.StreamResult) {
		original := data
		var streamResponse dto.ResponsesStreamResponse
		if data != "" {
			if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
				logger.LogError(c, common.LogText("failed to unmarshal stream response: %s", err.Error()))
				sr.Error(err)
				return
			}
			if streamResponse.Response != nil {
				if streamResponse.Response.ID != "" && (streamResponse.Type == "response.created" || streamResponse.Type == "response.completed" || streamResponse.Type == "response.done") {
					responseID = streamResponse.Response.ID
				}
				data = string(rewriteSGLangResponsesCreatedAt(info, []byte(data), "response.created_at", streamResponse.Response.CreatedAt))
			}
			accumulator.Observe(&streamResponse, common.StringToByteSlice(data))
			// A client may send its continuation as soon as it reads the terminal
			// frame. Publish the upstream's successful binding before that flush.
			if (streamResponse.Type == "response.completed" || streamResponse.Type == "response.done") &&
				info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) && !info.StreamStatus.HasErrors() {
				service.RecordResponsesBinding(c, responseID)
			}
			if data != original {
				// SGLang timestamps need an integer even if the upstream used
				// multiple SSE data fields for the JSON payload.
				if strings.Contains(frame, original) {
					frame = strings.Replace(frame, original, data, 1)
				} else {
					frame = "event: " + streamResponse.Type + "\ndata: " + data + "\n\n"
				}
			}
		}
		if _, err := c.Writer.Write(common.StringToByteSlice(frame)); err != nil {
			sr.Stop(err)
			return
		}
		if err := helper.FlushWriter(c); err != nil {
			sr.Stop(err)
			return
		}
		if (streamResponse.Type == "response.completed" || streamResponse.Type == "response.done") &&
			streamResponse.Response != nil && info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) {
			sr.Done()
		}
	})

	if failure != nil {
		return nil, failure
	}
	return accumulator.Finish(), nil
}

func rewriteSGLangResponsesCreatedAt(info *relaycommon.RelayInfo, payload []byte, path string, createdAt dto.IntValue) []byte {
	if info.GetChannelType() != constant.ChannelTypeSGLang {
		return payload
	}
	if !ojson.GetBytes(payload, path).Exists() {
		return payload
	}
	patched, err := ojson.SetBytes(payload, path, int(createdAt))
	if err != nil {
		return payload
	}
	return patched
}
