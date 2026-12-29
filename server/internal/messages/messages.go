// Package messages defines localized diagnostics exchanged over control channels.
package messages

import (
	_ "embed"
	"encoding/json"
	"maps"
	"regexp"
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

// Marshal sends a code and arguments for catalog messages. Uncatalogued diagnostics keep their text.
// Call only for status and error packets, never for file or terminal data.
func Marshal(packet map[string]any) ([]byte, error) {
	rewritten := false
	for _, field := range []string{"error", "message"} {
		code, _ := packet[field].(string)
		if _, ok := catalog[code]; !ok {
			continue
		}
		if !rewritten {
			packet = maps.Clone(packet)
			rewritten = true
		}
		switch code {
		case "file_invalid_size", "file_too_large", "zip_too_large":
			packet[field+"_args"] = []string{strconv.Itoa(product.MaxTransferFileMB)}
		}
		packet[field+"_code"] = code
		delete(packet, field)
	}
	return json.Marshal(packet)
}

type Fields struct {
	ErrorCode   string   `json:"error_code,omitempty"`
	ErrorArgs   []string `json:"error_args,omitempty"`
	MessageCode string   `json:"message_code,omitempty"`
	MessageArgs []string `json:"message_args,omitempty"`
}

var (
	languageRange = regexp.MustCompile(`^[a-z]{1,8}(?:-[a-z0-9]{1,8})*$`)
	qualityValue  = regexp.MustCompile(`^(?:0(?:\.[0-9]{0,3})?|1(?:\.0{0,3})?)$`)
)

// PreferEnglish uses the highest-weight language range. Equal weights retain
// the header order, and an empty header or wildcard uses the Chinese default.
func PreferEnglish(header string) bool {
	var preferred string
	var best float64
	for entry := range strings.SplitSeq(header, ",") {
		tag, parameters, weighted := strings.Cut(entry, ";")
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag != "*" && !languageRange.MatchString(tag) {
			continue
		}
		weight := 1.0
		if weighted {
			key, value, ok := strings.Cut(parameters, "=")
			value = strings.TrimSpace(value)
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") || !qualityValue.MatchString(value) {
				continue
			}
			weight, _ = strconv.ParseFloat(value, 64)
		}
		if weight > best {
			preferred, best = tag, weight
		}
	}
	return preferred != "" && preferred != "*" && preferred != "zh" && !strings.HasPrefix(preferred, "zh-")
}
