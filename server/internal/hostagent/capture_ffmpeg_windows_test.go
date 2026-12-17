//go:build windows

package hostagent

import (
	"testing"
)

func TestRotationDegreesForDisplayOrientation(t *testing.T) {
	cases := []struct {
		orientation uint32
		want        int
	}{
		{0, 0},
		{1, 90},
		{2, 180},
		{3, 270},
		{99, 0},
	}
	for _, tc := range cases {
		if got := rotationDegreesForDisplayOrientation(tc.orientation); got != tc.want {
			t.Fatalf("rotationDegreesForDisplayOrientation(%d) = %d, want %d", tc.orientation, got, tc.want)
		}
	}
}
