package capture

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSelectMFTRateMode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		vendor   uint32
		h264     bool
		accepted int
		want     []uint32
		mode     string
	}{
		{"AMD AVC", 0x1002, true, 1, []uint32{1}, "peak-constrained VBR"},
		{"CBR only", 0x1002, true, 0, []uint32{1, 0}, "CBR"},
		{"unsupported", 0x1002, true, -1, []uint32{1, 0}, "driver default"},
		{"AMD HEVC", 0x1002, false, 1, nil, ""},
		{"Intel AVC", 0x8086, true, 1, nil, ""},
		{"NVIDIA AVC", 0x10de, true, 1, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes []uint32
			got := selectMFTRateMode(tc.vendor, tc.h264, func(value uint32) bool {
				writes = append(writes, value)
				return int(value) == tc.accepted
			})
			if got != tc.mode || !slices.Equal(writes, tc.want) {
				t.Fatalf("got %q after %v, want %q after %v", got, writes, tc.mode, tc.want)
			}
		})
	}
}

func TestNativeRetryAfterMissingDesktop(t *testing.T) {
	missing := mftWatchdog(4*time.Second, true, 1, 0, 181)
	stalled := mftWatchdog(4*time.Second, true, 1, 1, 2)
	if !errors.Is(missing, errDXGIFirstFrame) || errors.Is(stalled, errDXGIFirstFrame) {
		t.Fatal("capture timeout confused with outstanding encoder output")
	}
	if !retryNativeGPU(missing, 1, false) || retryNativeGPU(missing, 2, true) {
		t.Fatal("expected a single DXGI reopen")
	}
	if retryNativeGPU(stalled, 1, false) || !retryNativeGPU(stalled, 3, true) || retryNativeGPU(stalled, 4, true) {
		t.Fatal("unexpected change to ordinary native retries")
	}
}

func TestMFTWatchdog(t *testing.T) {
	const expired = 3*time.Second + time.Millisecond
	for _, tc := range []struct {
		name                     string
		elapsed                  time.Duration
		first                    bool
		ready, pending, timeouts int
		want                     string
	}{
		{"deadline", 3 * time.Second, true, 1, 0, 180, ""},
		{"no desktop frame", expired, true, 1, 0, 181, "DXGI first desktop frame unavailable (AcquireNextFrame timeouts=181, input credits=1, submitted=0)"},
		{"no input credit", expired, true, 0, 0, 0, "hardware MFT stalled"},
		{"no acquire evidence", expired, true, 1, 0, 0, "hardware MFT stalled"},
		{"submitted after timeout", expired, true, 1, 1, 1, "hardware MFT stalled"},
		{"idle desktop", expired, false, 1, 0, 1, ""},
		{"later output missing", expired, false, 1, 1, 1, "hardware MFT stalled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := mftWatchdog(tc.elapsed, tc.first, tc.ready, tc.pending, tc.timeouts)
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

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
func TestNativeOnly(t *testing.T) {
	keys := []string{"XDESK_ENCODER", "XDESK_NATIVE_ONLY", "XDESK_DISABLE_FFMPEG_HW"}
	for _, k := range keys {
		t.Setenv(k, "")
	}
	if NativeWindows(os.Getenv("XDESK_ENCODER")) {
		t.Fatal("default must allow GPU fallback")
	}
	for _, k := range keys {
		value := "1"
		if k == "XDESK_ENCODER" {
			value = "native"
		}
		t.Setenv(k, value)
		if !NativeWindows(os.Getenv("XDESK_ENCODER")) {
			t.Fatal(k)
		}
		t.Setenv(k, "")
	}
}
