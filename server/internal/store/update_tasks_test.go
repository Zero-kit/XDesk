package store

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/semver"
)

func TestUpdateTaskAndroidRebuildRequiresTargetBuild(t *testing.T) {
	task := &UpdateTask{Status: "pending", Version: "1.2.3", BuildCode: 42}
	report := TaskReport{Status: "satisfied", Version: task.Version, BuildCode: 41}
	if validTaskReport(task, report) {
		t.Fatal("an older build must not satisfy a same-version update")
	}
	report.BuildCode = task.BuildCode
	if !validTaskReport(task, report) {
		t.Fatal("the installed target build must satisfy the pending update")
	}
	task.Status = "awaiting_confirmation"
	report.Status = "succeeded"
	if !validTaskReport(task, report) {
		t.Fatal("the target build must confirm installation")
	}
	report.BuildCode++
	if validTaskReport(task, report) {
		t.Fatal("a different build must not confirm installation")
	}
}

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
		_, err := s.ReportUpdateTask(session, task.ID, TaskReport{Status: status, Version: version}, AuditLog{UserID: "owner"})
		return err
	}
	if err := report("other", "downloading", ""); !errors.Is(err, ErrForbidden) {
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

func TestExpiredInstallationAllowsNewTaskWithoutStatusRead(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "updates.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateUser(User{ID: "owner", Username: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertDevice(Device{ID: "device", UserID: "owner"}); err != nil {
		t.Fatal(err)
	}
	target := UpdateTask{DeviceID: "device", Channel: "stable", Version: "0.6.3"}
	audit := AuditLog{UserID: "owner"}
	old, err := s.CreateUpdateTask(target, audit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE device_update_tasks SET status='installing', installing_started_at=? WHERE id=?`,
		time.Now().Add(-11*time.Minute).Unix(), old.ID); err != nil {
		t.Fatal(err)
	}
	retry, err := s.CreateUpdateTask(target, audit)
	if err != nil || retry == nil || retry.ID == old.ID {
		t.Fatalf("new task after timeout: %+v, %v", retry, err)
	}
	var status string
	if err := s.db.QueryRow(`SELECT status FROM device_update_tasks WHERE id=?`, old.ID).Scan(&status); err != nil || status != "timed_out" {
		t.Fatalf("old task status=%q, error=%v", status, err)
	}
}

func TestEndWaitingPreservesTaskStateAndAuditsLateInstallation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "updates.db"))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	defer s.Close()

	const owner, device, session = "owner", "android", "handset"
	must(s.CreateUser(User{ID: owner, Username: owner}))
	must(s.CreateSession(Session{ID: session, UserID: owner}))
	_, err = s.UpsertDevice(Device{ID: device, UserID: owner})
	must(err)
	must(s.BindUpdateDevice(owner, session, device, "credential"))
	_, _, err = s.ReportUpdatePolicy(owner, session, UpdateReceipt{Channel: "stable", Version: "0.6.2", BuildCode: 6})
	must(err)

	audit := AuditLog{UserID: owner, DeviceID: device, SourceDevice: "handset", RemoteIP: "127.0.0.1"}
	target := UpdateTask{DeviceID: device, Channel: "stable", Version: "0.6.3", BuildCode: 7, AssetName: "XDesk-android-v0.6.3.apk"}
	waiting := func() *UpdateTask {
		task, err := s.CreateUpdateTask(target, audit)
		must(err)
		for _, status := range []string{"downloading", "verifying", "awaiting_confirmation"} {
			changed, err := s.ReportUpdateTask(session, task.ID, TaskReport{Status: status}, audit)
			must(err)
			if !changed {
				t.Fatalf("expected transition to %s", status)
			}
		}
		return task
	}

	task := waiting()
	if err := s.CancelUpdateTask(audit, task.ID, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("ordinary cancellation during confirmation: %v", err)
	}
	must(s.CancelUpdateTask(audit, task.ID, true))
	next := waiting()
	success := TaskReport{Status: "succeeded", Version: target.Version, BuildCode: target.BuildCode}
	for range 2 {
		changed, err := s.ReportUpdateTask(session, task.ID, success, audit)
		if changed || !errors.Is(err, ErrConflict) {
			t.Fatalf("late receipt changed task = %v, error = %v", changed, err)
		}
	}
	entries, err := s.ListAuditLogs(owner, 50)
	must(err)
	count := 0
	for _, entry := range entries {
		if entry.Detail == taskAuditDetail(task, "late_receipt_ignored") {
			count++
			if entry.SourceDevice != audit.SourceDevice || entry.RemoteIP != audit.RemoteIP {
				t.Fatalf("missing receipt audit metadata: %+v", entry)
			}
		}
	}
	if count != 1 {
		t.Fatalf("late receipt logged %d times", count)
	}
	latest, err := s.LatestUpdateTask(owner, device)
	must(err)
	if latest == nil || latest.ID != next.ID || latest.Status != "awaiting_confirmation" {
		t.Fatalf("late receipt affected the replacement task: %+v", latest)
	}
	changed, err := s.ReportUpdateTask(session, next.ID, success, audit)
	must(err)
	if !changed {
		t.Fatal("missed installer callback prevented successful recovery")
	}
}

func TestUpdateTargetChecksOwnerAndSession(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, name := range []string{"owner", "other"} {
		if err := s.CreateUser(User{ID: name, Username: name}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateSession(Session{ID: name, UserID: name, TokenHash: name}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.UpsertDevice(Device{ID: "target", Name: "target", OS: "darwin arm64", UserID: "owner"}); err != nil {
		t.Fatal(err)
	}
	for _, identity := range [][2]string{{"owner", "other"}, {"other", "other"}, {"owner", "missing"}} {
		if _, _, err := s.UpdateTarget(identity[0], identity[1], "target"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("identity %v, got %v", identity, err)
		}
	}
	os, p, err := s.UpdateTarget("owner", "owner", "target")
	if err != nil || os != "darwin arm64" || p.Effective != "stable" || p.Revision != 0 {
		t.Fatalf("lookup got %s, %+v, %v", os, p, err)
	}
}

func TestScheduleUpdateAfterLocalChannelOverride(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "updates.db"))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	defer s.Close()
	must(s.CreateUser(User{ID: "owner", Username: "owner"}))
	must(s.CreateSession(Session{ID: "local", UserID: "owner"}))
	_, err = s.UpsertDevice(Device{ID: "device", UserID: "owner"})
	must(err)
	must(s.BindUpdateDevice("owner", "local", "device", "credential"))

	target := UpdateTask{DeviceID: "device", Channel: "stable", Version: "0.6.3"}
	audit := AuditLog{UserID: "owner", DeviceID: "device"}
	_, _, err = s.ReportUpdatePolicy("owner", "local", UpdateReceipt{Channel: "preview", Version: "0.6.2"})
	must(err)
	if _, err := s.CreateUpdateTask(target, audit); !errors.Is(err, ErrUpdateChannelMismatch) {
		t.Fatalf("expected confirmed local override to block scheduling, got %v", err)
	}
	latest, err := s.LatestUpdateTask("owner", "device")
	must(err)
	if latest != nil {
		t.Fatalf("blocked request left a queued task: %+v", latest)
	}
	// The controller resends the policy. The previous receipt is now stale,
	// so a device that is still syncing can queue a task again.
	must(s.SetDeviceUpdatePolicy("stable", false, audit))
	_, policy, err := s.UpdateTarget("owner", "local", "device")
	must(err)
	target.PolicyRevision = policy.Revision
	_, err = s.CreateUpdateTask(target, audit)
	must(err)
}

func TestSharedVersionOrdering(t *testing.T) {
	data, err := os.ReadFile("../../../config/testdata/semver.tsv")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.Fields(line)
		a, b, want := fields[0], fields[1], fields[2]
		if want == "invalid" {
			if ValidUpdateTag("v"+a) || satisfiesUpdateTarget(&UpdateTask{Version: a}, TaskReport{Version: b}) {
				t.Errorf("invalid version accepted: %s", a)
			}
			continue
		}
		if !ValidUpdateTag("v"+a) || !ValidUpdateTag("v"+b) || strconv.Itoa(semver.Compare("v"+a, "v"+b)) != want {
			t.Errorf("version precedence: %s", line)
		}
	}
}
