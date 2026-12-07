package claudemessages

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeToResponsesDowngradesToolReferenceBlocks(t *testing.T) {
	req := &dto.ClaudeRequest{
		Model: "claude-opus-5-5",
		Messages: []dto.ClaudeMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{
						"type":        "tool_result",
						"tool_use_id": "toolu_1",
						"content": []any{
							map[string]any{"type": "tool_reference", "tool_name": "mcp__github__search"},
						},
					},
					map[string]any{
						"type":        "tool_result",
						"tool_use_id": "toolu_2",
						"content": []any{
							map[string]any{"type": "text", "text": "found 1 tool"},
							map[string]any{"type": "tool_reference", "tool_name": "mcp__slack__post"},
							map[string]any{"type": "tool_reference"},
						},
					},
					map[string]any{
						"type":      "tool_reference",
						"tool_name": "mcp__jira__get_issue",
					},
				},
			},
		},
	}

	converted, err := ClaudeMessagesRequestToOpenAIResponses(context.Background(), *req, nil)
	require.NoError(t, err)

	var items []map[string]any
	require.NoError(t, json.Unmarshal(converted.Input, &items))
	require.Len(t, items, 3)

	// toolu_1: single tool_reference inside tool_result -> input_text summary
	assert.Equal(t, "function_call_output", items[0]["type"])
	assert.Equal(t, "toolu_1", items[0]["call_id"])
	out0, ok := items[0]["output"].([]any)
	require.True(t, ok)
	require.Len(t, out0, 1)
	assert.Equal(t, map[string]any{"type": "input_text", "text": "[tool_reference: mcp__github__search]"}, out0[0])

	// toolu_2: text + named + unnamed tool_reference
	assert.Equal(t, "function_call_output", items[1]["type"])
	out1, ok := items[1]["output"].([]any)
	require.True(t, ok)
	require.Len(t, out1, 3)
	assert.Equal(t, map[string]any{"type": "input_text", "text": "found 1 tool"}, out1[0])
	assert.Equal(t, map[string]any{"type": "input_text", "text": "[tool_reference: mcp__slack__post]"}, out1[1])
	assert.Equal(t, map[string]any{"type": "input_text", "text": "[tool_reference]"}, out1[2])

	// top-level user message tool_reference -> input_text summary
	assert.Equal(t, "user", items[2]["role"])
	msgContent, ok := items[2]["content"].([]any)
	require.True(t, ok)
	require.Len(t, msgContent, 1)
	assert.Equal(t, map[string]any{"type": "input_text", "text": "[tool_reference: mcp__jira__get_issue]"}, msgContent[0])
}
