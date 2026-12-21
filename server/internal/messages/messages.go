// Package messages defines localized diagnostics exchanged over control channels.
package messages

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"

	"xdesk/server/internal/product"
)

//go:embed catalog.json
var data []byte
var catalog map[string][2]string

func init() {
	if err := json.Unmarshal(data, &catalog); err != nil {
		panic(err)
	}
}

// Text substitutes once, so names containing placeholders are preserved.
func Text(code string, args []string, fallback string, english bool) string {
	pair, ok := catalog[code]
	if !ok {
		return fallback
	}
	text := pair[0]
	if english {
		text = pair[1]
	}
	if (len(args) == 0 && strings.Contains(text, "{0}")) || (len(args) < 2 && strings.Contains(text, "{1}")) {
		return fallback
	}
	if len(args) == 0 {
		return text
	}
	if len(args) == 1 {
		return strings.ReplaceAll(text, "{0}", args[0])
	}
	return strings.NewReplacer("{0}", args[0], "{1}", args[1]).Replace(text)
}

// Marshal keeps the legacy readable field alongside its machine-readable code.
// Call only for status and error packets, never for file or terminal data.
func Marshal(packet map[string]any) ([]byte, error) {
	for _, field := range []string{"error", "message"} {
		code, _ := packet[field].(string)
		if _, ok := catalog[code]; !ok {
			continue
		}
		args, _ := packet[field+"_args"].([]string)
		switch code {
		case "file_invalid_size", "file_too_large", "zip_too_large":
			args = []string{strconv.Itoa(product.MaxTransferFileMB)}
			packet[field+"_args"] = args
		}
		packet[field+"_code"] = code
		packet[field] = Text(code, args, code, false)
	}
	return json.Marshal(packet)
}

type Fields struct {
	ErrorCode   string   `json:"error_code,omitempty"`
	ErrorArgs   []string `json:"error_args,omitempty"`
	MessageCode string   `json:"message_code,omitempty"`
	MessageArgs []string `json:"message_args,omitempty"`
}

// PreferEnglish resolves the first locale requested by XDesk clients.
func PreferEnglish(header string) bool {
	tag, _, _ := strings.Cut(header, ",")
	tag, _, _ = strings.Cut(tag, ";")
	tag = strings.ToLower(strings.TrimSpace(tag))
	return tag != "" && tag != "*" && tag != "zh" && !strings.HasPrefix(tag, "zh-")
}
