package helper

import (
	"bytes"
	"iter"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
)

// ResponsesSSEData extracts the data fields without changing the wire frame.
// Joining data lines with a newline is part of the SSE protocol.
func ResponsesSSEData(frame string) string {
	var first string
	var rest strings.Builder
	for line := range strings.SplitSeq(frame, "\n") {
		value, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		value = strings.TrimSuffix(strings.TrimPrefix(value, " "), "\r")
		if first == "" {
			first = value
			continue
		}
		rest.WriteByte('\n')
		rest.WriteString(value)
	}
	return strings.TrimSpace(first + rest.String())
}

const ResponsesPreludeBudget = 64 << 10

// Preserve SSE delimiters, comments and CRLF. Some compatible providers omit
// blank separators between complete, single-line JSON events.
func splitResponsesFrames() func([]byte, bool) (int, []byte, error) {
	offset, scanned := 0, 0
	remaining := ResponsesPreludeBudget
	completeData := false
	return func(data []byte, atEOF bool) (int, []byte, error) {
		for offset < len(data) {
			if completeData && (bytes.HasPrefix(data[offset:], []byte("data:")) || bytes.HasPrefix(data[offset:], []byte("event:"))) {
				end := offset
				offset, scanned, completeData = 0, 0, false
				if remaining >= 0 {
					remaining = max(0, remaining-end)
				}
				return end, append(data[:end:end], '\n'), nil
			}
			newline := bytes.IndexByte(data[scanned:], '\n')
			if newline < 0 {
				scanned = len(data)
				break
			}
			newline += scanned
			line := bytes.TrimSuffix(data[offset:newline], []byte("\r"))
			offset, scanned = newline+1, newline+1
			if len(line) == 0 {
				end := offset
				offset, scanned, completeData = 0, 0, false
				if remaining >= 0 {
					remaining = max(0, remaining-end)
				}
				return end, data[:end], nil
			}
			if bytes.HasPrefix(line, []byte("data:")) {
				line = bytes.TrimSpace(line[5:])
				completeData = (bytes.HasSuffix(line, []byte("}")) && ojson.ValidBytes(line)) || bytes.Equal(line, []byte("[DONE]"))
			}
		}
		if atEOF && len(data) != 0 {
			offset, scanned, completeData = 0, 0, false
			frame := bytes.TrimRight(data, "\r\n")
			return len(data), append(frame[:len(frame):len(frame)], '\n', '\n'), nil
		}
		// Wake the consumer even if the upstream pauses inside a giant
		// frame. The scanner retains the partial frame for normal parsing.
		// A small, fragmented error following an exactly full prelude must
		// still be classifiable when the rest of that error arrives.
		if remaining >= 0 && len(data) > remaining &&
			(len(data) > ResponsesPreludeBudget || bytes.HasPrefix(data, []byte(":")) || partialResponsesPrelude(data)) {
			remaining = -1
			return 0, []byte{}, nil
		}
		return 0, nil, nil
	}
}

// ResponsesFrames replays the bounded wire prefix using the upstream parser.
func ResponsesFrames(wire string) iter.Seq[string] {
	return func(yield func(string) bool) {
		split := splitResponsesFrames()
		for remaining := wire; remaining != ""; {
			end, frame, _ := split(common.StringToByteSlice(remaining), true)
			if !yield(string(frame)) {
				return
			}
			remaining = remaining[end:]
		}
	}
}

func IsResponsesPrelude(kind string) bool {
	switch kind {
	case "response.created", "response.in_progress", "response.metadata", "codex.response.metadata", "codex.rate_limits":
		return true
	}
	return false
}

func partialResponsesPrelude(data []byte) bool {
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		if value, ok := bytes.CutPrefix(line, []byte("event:")); ok {
			return IsResponsesPrelude(string(bytes.TrimSpace(value)))
		}
		if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			return IsResponsesPrelude(ojson.GetBytesNoCopy(value, "type").Str)
		}
	}
	return false
}
