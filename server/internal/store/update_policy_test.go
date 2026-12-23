package store

import (
	"errors"
	"testing"
)

func TestUpdatePolicyRevisionsAndReceipts(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(s.CreateUser(User{ID: "owner", Username: "owner"}))
	for _, id := range []string{"one", "two", "other-session"} {
		check(s.CreateSession(Session{ID: id, UserID: "owner"}))
	}
	for _, id := range []string{"one", "two"} {
		_, err := s.UpsertDevice(Device{ID: id, UserID: "owner", Name: id})
		check(err)
		check(s.BindUpdateDevice("owner", id, id, id+"-credential-hash"))
	}
	if err := s.BindUpdateDevice("owner", "one", "two", "two-credential-hash"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("bound session could change devices: %v", err)
	}
	if err := s.BindUpdateDevice("owner", "other-session", "two", "wrong"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another session could bind without the device credential: %v", err)
	}
	receipt := UpdateReceipt{Channel: "stable", Revision: 0, Version: "0.6.2"}
	if _, _, err := s.ReportUpdatePolicy("owner", "other-session", receipt); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unbound session could report: %v", err)
	}
	snapshot, err := s.GetUpdatePolicies("owner", "one")
	check(err)
	if snapshot.LocalDeviceID != "one" || snapshot.Devices[0].ReportedRev != nil {
		t.Fatalf("unexpected initial state: %+v", snapshot)
	}
	id, changed, err := s.ReportUpdatePolicy("owner", "one", receipt)
	check(err)
	if id != "one" || !changed {
		t.Fatal("initial revision zero was not accepted")
	}
	_, changed, err = s.ReportUpdatePolicy("owner", "one", receipt)
	check(err)
	if changed {
		t.Fatal("duplicate receipt was treated as a change")
	}
	check(s.SetDeviceUpdatePolicy("stable", true, AuditLog{UserID: "owner", DeviceID: "two"}))
	for _, wantChanged := range []bool{true, false} {
		changed, err := s.SetDefaultUpdateChannel("preview", AuditLog{UserID: "owner"})
		check(err)
		if changed != wantChanged {
			t.Fatalf("default change = %t, want %t", changed, wantChanged)
		}
	}
	snapshot, err = s.GetUpdatePolicies("owner", "one")
	check(err)
	follow, override := snapshot.Devices[0], snapshot.Devices[1]
	if follow.Effective != "preview" || follow.Revision != 1 || follow.ReportedRev == nil || *follow.ReportedRev != 0 {
		t.Fatalf("follower and receipt mismatch: %+v", follow)
	}
	if override.Effective != "stable" || override.Revision != 1 || !override.Locked || override.ReportedRev != nil {
		t.Fatalf("overridden device changed: %+v", override)
	}
	if _, _, err := s.ReportUpdatePolicy("owner", "one", receipt); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale receipt was accepted: %v", err)
	}
	receipt.Revision = 1
	receipt.Channel = "preview"
	if _, _, err := s.ReportUpdatePolicy("owner", "two", receipt); !errors.Is(err, ErrConflict) {
		t.Fatalf("mismatched locked-channel receipt was accepted: %v", err)
	}
	_, _, err = s.ReportUpdatePolicy("owner", "one", receipt)
	check(err)
	logs, err := s.ListAuditLogs("owner", 10)
	check(err)
	if len(logs) != 2 {
		t.Fatalf("expected audit for each actual edit, got %+v", logs)
	}
}
