package main

import (
	"testing"

	"xdesk/server/internal/endpointkey"
)

func TestHostAccessKey(t *testing.T) {
	old := endpointkey.Generate()
	for _, managed := range []bool{false, true} {
		if key, err := hostAccessKey(false, managed, old); key != "" || err == nil {
			t.Fatal("old key authorized host without consent")
		}
	}
	first, err := hostAccessKey(true, false, old)
	if err != nil || !endpointkey.Valid(first) || first == old {
		t.Fatal("standalone host reused an environment key")
	}
	second, err := hostAccessKey(true, false, "")
	if err != nil || !endpointkey.Valid(second) || first == second {
		t.Fatal("standalone host did not create a fresh key")
	}
	for _, invalid := range []string{"", "invalid"} {
		if key, err := hostAccessKey(true, true, invalid); key != "" || err == nil {
			t.Fatal("invalid desktop key accepted")
		}
	}
	if key, err := hostAccessKey(true, true, first); key != first || err != nil {
		t.Fatal("desktop key was lost")
	}
}
