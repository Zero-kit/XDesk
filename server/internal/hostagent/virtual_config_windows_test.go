package hostagent

import (
	"errors"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsReadDisplayPathsResizesOnTopologyChange(t *testing.T) {
	sizing, querying := 0, 0
	paths, modes, err := readDisplayPaths(
		func(count, n *uint32) syscall.Errno {
			sizing++
			*count, *n = uint32(sizing), uint32(2*sizing)
			return 0
		},
		func(paths []ccdPath, modes []ccdMode, count, n *uint32) syscall.Errno {
			querying++
			if len(paths) != querying || len(modes) != 2*querying {
				t.Fatalf("attempt %d reused stale buffer sizes", querying)
			}
			if querying == 1 {
				return windows.ERROR_INSUFFICIENT_BUFFER
			}
			*count, *n = 1, 2
			return 0
		},
	)
	if err != nil || sizing != 2 || querying != 2 || len(paths) != 1 || len(modes) != 2 {
		t.Fatalf("sizing=%d querying=%d paths=%d modes=%d err=%v", sizing, querying, len(paths), len(modes), err)
	}
}

func TestWindowsReadDisplayPathsBoundsRetries(t *testing.T) {
	for _, tc := range []struct {
		status   syscall.Errno
		attempts int
	}{
		{windows.ERROR_INSUFFICIENT_BUFFER, 3},
		{windows.ERROR_ACCESS_DENIED, 1},
	} {
		queries := 0
		_, _, err := readDisplayPaths(
			func(count, n *uint32) syscall.Errno {
				*count, *n = 1, 1
				return 0
			},
			func([]ccdPath, []ccdMode, *uint32, *uint32) syscall.Errno {
				queries++
				return tc.status
			},
		)
		if !errors.Is(err, tc.status) || queries != tc.attempts {
			t.Fatalf("status=%v queries=%d err=%v", tc.status, queries, err)
		}
	}
}
