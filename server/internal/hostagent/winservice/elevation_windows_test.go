//go:build windows

package winservice

import (
	"strings"
	"testing"

	"xdesk/server/internal/endpointkey"

	"golang.org/x/sys/windows"
)

func TestElevationMappingRequestAndResult(t *testing.T) {
	handle, err := windows.CreateFileMapping(windows.InvalidHandle, nil, windows.PAGE_READWRITE, 0, serviceElevationLimit, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	req := serviceElevationRequest{Token: "fixture", EndpointKey: endpointkey.Generate()}
	err = withServiceElevationView(handle, func(from elevationView) error {
		if err := from.write(req); err != nil {
			return err
		}
		if err := withServiceElevationView(handle, func(to elevationView) error {
			var got serviceElevationRequest
			if err := to.read(&got); err != nil {
				return err
			}
			if got.Token != req.Token || got.EndpointKey != req.EndpointKey {
				t.Fatal("lost paired credential in service request")
			}
			return to.write(serviceElevationResult{Error: "fixture result"})
		}); err != nil {
			return err
		}
		var result serviceElevationResult
		if err := from.read(&result); err != nil {
			return err
		}
		if result.Error != "fixture result" {
			t.Fatal("missing service result")
		}
		if err := from.write(strings.Repeat("x", serviceElevationLimit)); err == nil {
			t.Fatal("oversized service request accepted")
		}
		if err := from.store(&[serviceElevationLimit]byte{}); err != nil {
			return err
		}
		if err := from.read(&result); err == nil {
			t.Fatal("empty mapping accepted")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
