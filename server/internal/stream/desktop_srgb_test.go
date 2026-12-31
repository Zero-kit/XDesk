package stream

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestMarkDesktopSRGB(t *testing.T) {
	// The first two parameter sets are from the 800x1280 hardware color
	// fixture. Expected values cross-checked with FFmpeg's metadata BSFs.
	for _, tc := range []struct {
		name        string
		hevc        bool
		input, want string
	}{
		{"AVC High", false,
			"67640420acd140c80a1bff000100014202020280000003008000001e47844232c0",
			"67640420acd140c80a1bff0001000142021a0280000003008000001e47844232c0"},
		{"HEVC Main", true,
			"420101016000000300b00000030000030078a0068200501c23f2e490a564b8ffc00040005a808080820000030002000003003d88",
			"420101016000000300b00000030000030078a0068200501c23f2e490a564b8ffc00040005a808680820000030002000003003d88"},
		{"AVC Baseline", false,
			"6742c020d900c80a1b016a020202800000030080000019078c1924",
			"6742c020d900c80a1b016a021a02800000030080000019078c1924"},
		{"AVC Main", false,
			"674d4020eca064050d80b501010140000003004000000c83c60c6580",
			"674d4020eca064050d80b5010d0140000003004000000c83c60c6580"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := func(sps string) []byte {
				b, err := hex.DecodeString("000000010910000001" + sps + "00000001658884017f")
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			got, want := frame(tc.input), frame(tc.want)
			if !MarkDesktopSRGB(got, tc.hevc) || !bytes.Equal(got, want) {
				t.Fatalf("got %x, want %x", got, want)
			}
			if MarkDesktopSRGB(got, tc.hevc) || !bytes.Equal(got, want) {
				t.Fatal("already sRGB changed")
			}
		})
	}
}

func TestMarkDesktopSRGBLeavesUnrecognizedStreamsUntouched(t *testing.T) {
	for _, sps := range []string{
		"",
		"674d4020eca064050d80b502020140000003004000000c83c60c6580",                                   // unspecified primaries and transfer
		"67640420acd140c80a1bff00010001420202",                                                       // truncated
		"67640420acd140c80a1bff000100014602020280000003008000001e47844232c0",                         // full range
		"67640420acd140c80a1bff000100014202020c80000003008000001e47844232c0",                         // BT.601 matrix
		"67f40420acd140c80a1bff000100014202020280000003008000001e47844232c0",                         // 4:4:4 profile
		"42010102200000030090000003000003003ca00a080b9f7964a924caf016a12201208000003000800000301e04", // Main10
	} {
		b, err := hex.DecodeString("00000001" + sps)
		if err != nil {
			t.Fatal(err)
		}
		for _, hevc := range []bool{false, true} {
			v := bytes.Clone(b)
			if MarkDesktopSRGB(v, hevc) || !bytes.Equal(v, b) {
				t.Fatalf("modified %x", b)
			}
		}
	}
}
