package stream

import (
	"bytes"
	"encoding/json"
	"strings"
)

// IsFileControl classifies the payload after the WS control byte. Binary
// uploads and downloads start with 1 and 2, even for a short final chunk.
func IsFileControl(payload []byte) bool {
	if len(payload) == 0 {
		return false
	}
	if payload[0] == 1 || payload[0] == 2 {
		return true
	}
	// Skip parsing unrelated controls (including large clipboard images).
	if !bytes.Contains(payload, []byte(`"fs.`)) && !bytes.Contains(payload, []byte(`"file.`)) &&
		!bytes.Contains(payload, []byte(`"clipboard.files.`)) {
		return false
	}
	var header struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(payload, &header) == nil &&
		(strings.HasPrefix(header.Type, "fs.") || strings.HasPrefix(header.Type, "file.") ||
			strings.HasPrefix(header.Type, "clipboard.files."))
}
