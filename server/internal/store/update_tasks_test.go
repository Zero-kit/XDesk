package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestUpdateTaskSurvivesRestartAndRequiresDeviceBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "updates.db")
	s, err := Open(path)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	must(s.CreateUser(User{ID: "owner", Username: "owner"}))
	must(s.CreateSession(Session{ID: "local", UserID: "owner"}))
	must(s.CreateSession(Session{ID: "other", UserID: "owner"}))
	_, err = s.UpsertDevice(Device{ID: "device", UserID: "owner", Name: "Device"})
	must(err)
	must(s.BindUpdateDevice("owner", "local", "device", "credential"))
	target := UpdateTask{DeviceID: "device", Channel: "stable", Version: "0.6.3", AssetName: "XDesk.dmg"}
	task, err := s.CreateUpdateTask(target, AuditLog{UserID: "owner"})
	must(err)
	must(s.Close())
	s, err = Open(path)
	must(err)
	defer s.Close()
	pending, err := s.LocalUpdateTask("owner", "local")
	must(err)
	if pending == nil || pending.ID != task.ID || pending.Status != "pending" {
		t.Fatalf("lost pending task: %+v", pending)
	}
	report := func(session, status, version string) error {
		return s.ReportUpdateTask("owner", session, task.ID, TaskReport{Status: status, Version: version})
	}
	if err := report("other", "downloading", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unbound session reported update: %v", err)
	}
	if err := report("local", "downloading", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("download started before policy receipt: %v", err)
	}
	_, _, err = s.ReportUpdatePolicy("owner", "local", UpdateReceipt{Channel: "stable", Version: "0.6.2"})
	must(err)
	must(report("local", "downloading", ""))
	if err := report("local", "downloading", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate download accepted: %v", err)
	}
	if _, err := s.CreateUpdateTask(target, AuditLog{UserID: "owner"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second active update created: %v", err)
	}
	must(report("local", "verifying", ""))
	must(report("local", "installing", ""))
	if err := report("local", "succeeded", "0.6.2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong running version accepted: %v", err)
	}
	must(report("local", "succeeded", "0.6.3"))
}
