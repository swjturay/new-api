package constant

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPath2RelayMode(t *testing.T) {
	tests := []struct {
		path string
		want int
	}{
		{path: "/v1/alpha/search", want: RelayModeAlphaSearch},
		{path: "/v1/alpha/search?foo=1", want: RelayModeAlphaSearch},
		{path: "/backend-api/codex/responses/compact", want: RelayModeResponsesCompact},
		{path: "/responses?stream=true", want: RelayModeResponses},
		{path: "/alpha/search", want: RelayModeAlphaSearch},
		{path: "/models/test", want: RelayModeGemini},
		{path: "/images/generations", want: RelayModeImagesGenerations},
		{path: "/images/edits", want: RelayModeImagesEdits},
		{path: "/chat/completions", want: RelayModeChatCompletions},
		{path: "/v1/tools/search", want: RelayModeToolsSearch},
		{path: "/v1/tools/fetch", want: RelayModeToolsFetch},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			assert.Equal(t, tt.want, Path2RelayMode(tt.path))
		})
	}
}
