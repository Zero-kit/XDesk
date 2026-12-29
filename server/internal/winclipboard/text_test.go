package winclipboard

import "testing"

func TestTextFromUTF16StaysInsideClipboardAllocation(t *testing.T) {
	for _, tc := range []struct {
		units     []uint16
		truncated bool
		want      string
	}{
		{nil, false, ""},
		{[]uint16{'a', 0, 'b'}, false, "a"},
		{[]uint16{'a', 'b'}, false, ""},
		{[]uint16{'a', 'b'}, true, "ab"},
		{[]uint16{'a', 0xd83d}, true, "a"},
		{[]uint16{0xd83d, 0xde00, 0}, false, "😀"},
	} {
		if got := TextFromUTF16(tc.units, tc.truncated); got != tc.want {
			t.Fatalf("text from %x = %q, want %q", tc.units, got, tc.want)
		}
	}
}
