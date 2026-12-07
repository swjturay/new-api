package zhipu_4v

import (
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
)

func requestOpenAI2Zhipu(request dto.GeneralOpenAIRequest) *dto.GeneralOpenAIRequest {
	messages := make([]dto.Message, 0, len(request.Messages))
	for _, message := range request.Messages {
		if !message.IsStringContent() {
			mediaMessages := message.ParseContent()
			for j, mediaMessage := range mediaMessages {
				if mediaMessage.Type == dto.ContentTypeImageURL {
					imageUrl := mediaMessage.GetImageMedia()
					// check if base64
					if strings.HasPrefix(imageUrl.Url, "data:image/") {
						// 去除base64数据的URL前缀（如果有）
						if idx := strings.Index(imageUrl.Url, ","); idx != -1 {
							imageUrl.Url = imageUrl.Url[idx+1:]
						}
					}
					mediaMessage.ImageUrl = imageUrl
					mediaMessages[j] = mediaMessage
				}
			}
			message.SetMediaContent(mediaMessages)
		}
		messages = append(messages, dto.Message{
			Role:             message.Role,
			Content:          message.Content,
			Name:             message.Name,
			ReasoningContent: message.ReasoningContent,
			ToolCalls:        message.ToolCalls,
			ToolCallId:       message.ToolCallId,
		})
	}
	// Keep the outbound fields explicit because the shared DTO carries options for other providers.
	out := &dto.GeneralOpenAIRequest{
		Model:            request.Model,
		Stream:           request.Stream,
		StreamOptions:    request.StreamOptions,
		Messages:         messages,
		Temperature:      request.Temperature,
		TopP:             request.TopP,
		ResponseFormat:   request.ResponseFormat,
		ParallelTooCalls: request.ParallelTooCalls,
		Seed:             request.Seed,
		User:             request.User,
		PresencePenalty:  request.PresencePenalty,
		FrequencyPenalty: request.FrequencyPenalty,
		Tools:            request.Tools,
		ToolChoice:       request.ToolChoice,
		THINKING:         request.THINKING,
		ReasoningEffort:  request.ReasoningEffort,
	}
	switch stop := request.Stop.(type) {
	case string:
		out.Stop = []string{stop}
	case []string:
		if stop != nil {
			out.Stop = stop
		}
	case []any:
		// JSON arrays decode as []any because Stop has type any.
		sequences := make([]string, len(stop))
		for i, value := range stop {
			sequence, ok := value.(string)
			if !ok {
				sequences = nil
				break
			}
			sequences[i] = sequence
		}
		if sequences != nil {
			out.Stop = sequences
		}
	}
	if request.MaxTokens != nil || request.MaxCompletionTokens != nil {
		maxTokens := request.GetMaxTokens()
		out.MaxTokens = &maxTokens
	}
	return out
}
