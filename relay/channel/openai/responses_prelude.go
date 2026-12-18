package openai

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type responsesStreamMode int

const (
	bufferedChatResponses responsesStreamMode = iota
	streamingChatResponses
	directResponsesSSE
)

// Only this bounded prefix can be discarded. After commit the same callback
// receives every frame, including for clients expecting a single JSON document.
func scanResponses(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, mode responsesStreamMode, handle func(string, string, *helper.StreamResult)) *types.NewAPIError {
	var prelude strings.Builder
	var committed bool
	var failure *types.NewAPIError
	helper.ResponsesFrameScanner(c, resp, info, func(frame string, sr *helper.StreamResult) {
		// The wire scanner can wake on an empty token while a large frame is
		// still incomplete. Never let that internal wakeup commit the
		// response or flush a pre-output stream.
		if frame == "" {
			return
		}
		data := helper.ResponsesSSEData(frame)
		if !committed {
			var event struct {
				Type     string `json:"type"`
				Response struct {
					Status string `json:"status"`
				} `json:"response"`
			}
			_ = common.UnmarshalJsonStr(data, &event)
			if event.Type == "" {
				for line := range strings.SplitSeq(frame, "\n") {
					if name, ok := strings.CutPrefix(line, "event:"); ok {
						event.Type = strings.TrimSpace(name)
					}
				}
			}
			if event.Type == "response.done" && event.Response.Status == "failed" {
				event.Type = "response.failed"
			}
			switch event.Type {
			case "error", "response.error", "response.failed":
				upstream := parseResponsesEventError(data)
				if service.IsConcurrencyQueueTimeout(upstream) {
					failure = service.PreOutputQueueTimeout(upstream.Message)
				} else if service.IsUpstreamOverload(upstream, 0) {
					failure = service.PreOutputOverload(c, upstream.Message)
				} else if service.IsInvalidEncryptedContent(upstream) {
					failure = service.PreOutputInvalidEncryptedContent(upstream)
				} else if mode != directResponsesSSE {
					failure = responsesEventError(c, upstream)
				}
				if failure != nil {
					sr.Stop(failure)
					return
				}
			default:
				if frame != "" && (data == "" || helper.IsResponsesPrelude(event.Type)) && prelude.Len()+len(frame) <= helper.ResponsesPreludeBudget {
					prelude.WriteString(frame)
					return
				}
			}
			committed = true
			info.ResponsesOutputCommitted = true
			if mode != bufferedChatResponses {
				helper.SetUpstreamEventStreamHeaders(c, resp)
				c.Writer.WriteHeaderNow()
			}
			for held := range helper.ResponsesFrames(prelude.String()) {
				handle(held, helper.ResponsesSSEData(held), sr)
				if sr.IsStopped() {
					return
				}
			}
			prelude.Reset()
		}
		if frame != "" {
			handle(frame, data, sr)
		} else if mode != bufferedChatResponses {
			if err := helper.FlushWriter(c); err != nil {
				sr.Stop(err)
			}
		}
	})
	info.StreamStatus.RequireTerminal()
	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	if !committed && failure == nil {
		if err := c.Request.Context().Err(); err != nil {
			return types.NewOpenAIError(err, types.ErrorCodeEmptyResponse, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
		}
		if mode == bufferedChatResponses && info.StreamStatus.EndReason == relaycommon.StreamEndReasonDone {
			return nil
		}
		return types.NewOpenAIError(errors.New(i18n.T(c, i18n.MsgRelayResponsesEndedBeforeOutput)), types.ErrorCodeEmptyResponse, http.StatusBadGateway)
	}
	return failure
}

func parseResponsesEventError(data string) types.OpenAIError {
	var event struct {
		Code     string             `json:"code"`
		Message  string             `json:"message"`
		Error    *types.OpenAIError `json:"error"`
		Response struct {
			Error *types.OpenAIError `json:"error"`
		} `json:"response"`
	}
	_ = common.UnmarshalJsonStr(data, &event)
	if event.Error != nil && (strings.TrimSpace(event.Error.Message) != "" || strings.TrimSpace(event.Error.Type) != "" ||
		event.Error.Code != nil && strings.TrimSpace(fmt.Sprint(event.Error.Code)) != "") {
		return *event.Error
	}
	if event.Response.Error != nil && (strings.TrimSpace(event.Response.Error.Message) != "" || strings.TrimSpace(event.Response.Error.Type) != "" ||
		event.Response.Error.Code != nil && strings.TrimSpace(fmt.Sprint(event.Response.Error.Code)) != "") {
		return *event.Response.Error
	}
	if event.Error != nil {
		return *event.Error
	}
	if event.Response.Error != nil {
		return *event.Response.Error
	}
	return types.OpenAIError{Code: event.Code, Message: event.Message}
}

func responsesEventError(c *gin.Context, upstream types.OpenAIError) *types.NewAPIError {
	status := http.StatusBadGateway
	code, _ := upstream.Code.(string)
	for _, kind := range []string{upstream.Type, code} {
		switch kind {
		case "invalid_request_error", "context_length_exceeded":
			status = http.StatusBadRequest
		case "rate_limit_exceeded", "insufficient_quota":
			status = http.StatusTooManyRequests
		}
	}
	if strings.TrimSpace(upstream.Message) == "" {
		upstream.Message = i18n.T(c, i18n.MsgRelayResponsesStreamFailed)
	}
	return types.WithOpenAIError(upstream, status, types.ErrOptionWithSkipRetry())
}
