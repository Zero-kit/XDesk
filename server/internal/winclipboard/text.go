package winclipboard

import (
	"slices"
	"unicode/utf16"
)

const MaxTextUTF16Units = 256 * 1024

// TextFromUTF16 reads only the supplied units. An oversized allocation may
// have a terminator past the copy limit; keep its bounded prefix.
func TextFromUTF16(units []uint16, truncated bool) string {
	if end := slices.Index(units, 0); end >= 0 {
		return string(utf16.Decode(units[:end]))
	}
	if !truncated || len(units) == 0 {
		return ""
	}
	if last := units[len(units)-1]; last >= 0xd800 && last <= 0xdbff {
		units = units[:len(units)-1]
	}
	return string(utf16.Decode(units))
}
