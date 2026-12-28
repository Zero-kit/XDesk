package stream

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const (
	FileChunkUpload   byte = 0x01
	FileChunkDownload byte = 0x02
)

func ValidTransferID(id string) bool {
	return len(id) > 0 && len(id) <= 255 && utf8.ValidString(id)
}

// A reliable file frame contains a direction, UTF-8 ID length and ID,
// a big-endian chunk index relative to the resume point, and the raw bytes.
func EncodeFileChunk(kind byte, id string, index int, payload []byte) []byte {
	if (kind != FileChunkUpload && kind != FileChunkDownload) || !ValidTransferID(id) ||
		index < 0 || index >= MaxTransferFileBytes/FileChunkBytes || len(payload) == 0 || len(payload) > FileChunkBytes {
		return nil
	}
	frame := make([]byte, 2, 6+len(id)+len(payload))
	frame[0], frame[1] = kind, byte(len(id))
	frame = append(frame, id...)
	frame = binary.BigEndian.AppendUint32(frame, uint32(index))
	return append(frame, payload...)
}

func DecodeFileChunk(frame []byte) (id string, index int, payload []byte, ok bool) {
	if len(frame) < 2 || (frame[0] != FileChunkUpload && frame[0] != FileChunkDownload) {
		return "", 0, nil, false
	}
	header := 6 + int(frame[1])
	if len(frame) <= header || len(frame)-header > FileChunkBytes {
		return "", 0, nil, false
	}
	id = string(frame[2 : header-4])
	idx := binary.BigEndian.Uint32(frame[header-4 : header])
	if !ValidTransferID(id) || idx >= MaxTransferFileBytes/FileChunkBytes {
		return "", 0, nil, false
	}
	return id, int(idx), frame[header:], true
}

// IsFileControl classifies the payload after the WS control byte. Binary
// uploads and downloads start with 1 and 2, even for a short final chunk.
func IsFileControl(payload []byte) bool {
	if len(payload) == 0 {
		return false
	}
	if payload[0] == FileChunkUpload || payload[0] == FileChunkDownload {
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
