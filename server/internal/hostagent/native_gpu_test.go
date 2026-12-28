package hostagent

import (
	"os"
	"testing"
)

func TestDecoderReady(t *testing.T) {
	annex := func(ids ...byte) []byte {
		var data []byte
		for _, id := range ids {
			data = append(data, 0, 0, 1, id, 1, 4)
		}
		return data
	}
	for _, tc := range []struct {
		data     []byte
		hevc, ok bool
	}{
		{annex(9, 0x67, 0x68, 0x65), false, true},
		{annex(0x65), false, false},
		{annex(0x67, 0x68, 0x41), false, false},
		{annex(64, 66, 68, 38), true, true},
		{annex(66, 68, 38), true, false},
		{annex(64, 66, 68, 38), false, false},
		{nil, false, false},
	} {
		if decoderReady(tc.data, tc.hevc) != tc.ok {
			t.Errorf("hevc=%t data=%x", tc.hevc, tc.data)
		}
	}
}
func TestGPUPreference(t *testing.T) {
	for pref, id := range map[string]uint32{"amf": 0x1002, "nvenc": 0x10de, "qsv": 0x8086} {
		if !matchesVendor(pref, id) || matchesVendor(pref, 0) || !matchesVendor("auto", id) {
			t.Fatal(pref)
		}
	}
}
func TestNativeOnly(t *testing.T) {
	keys := []string{"XDESK_ENCODER", "XDESK_NATIVE_ONLY", "XDESK_DISABLE_FFMPEG_HW"}
	for _, k := range keys {
		t.Setenv(k, "")
	}
	if nativeWindowsCapture(os.Getenv("XDESK_ENCODER")) {
		t.Fatal("default must allow GPU fallback")
	}
	for _, k := range keys {
		value := "1"
		if k == "XDESK_ENCODER" {
			value = "native"
		}
		t.Setenv(k, value)
		if !nativeWindowsCapture(os.Getenv("XDESK_ENCODER")) {
			t.Fatal(k)
		}
		t.Setenv(k, "")
	}
}
