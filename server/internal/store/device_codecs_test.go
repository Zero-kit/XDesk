package store

import (
	"testing"
	"time"
)

func TestObservedCodecsClearedOnlyByExplicitReport(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateUser(User{ID: "owner", Username: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := Device{ID: "pc", UserID: "owner", Name: "PC", Codecs: "H.264,AV1"}
	if _, err = s.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	d.Codecs = ""
	if got, err := s.UpsertDevice(d); err != nil || got.Codecs != "H.264,AV1" {
		t.Fatal(err, got.Codecs)
	}
	d.CodecsReported = true
	if got, err := s.UpsertDevice(d); err != nil || got.Codecs != "" {
		t.Fatal(err, got.Codecs)
	}
	avc, empty := "H.264", ""
	for _, tc := range []struct {
		report *string
		want   string
	}{{&avc, avc}, {nil, avc}, {&empty, ""}} {
		if err := s.TouchDevice("owner", "pc", "", 0, tc.report, "", "", nil); err != nil {
			t.Fatal(err)
		}
		if got, err := s.GetDevice("owner", "pc"); err != nil || got.Codecs != tc.want {
			t.Fatal(err, got.Codecs)
		}
	}
}

func TestDeviceHeartbeatWritesOnlyWhenDueOrMetadataChanged(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateUser(User{ID: "owner", Username: "owner"}); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1700000000, 0)
	if _, err := s.UpsertDevice(Device{
		UserID: "owner", ID: "pc", Name: "PC", LastSeenAt: start.Unix(),
		Resolution: "1920x1080", RefreshRate: 60, Codecs: "H.264",
		LANIP: "10.0.0.1", Version: "0.6.4", AllowRemoteControl: true,
	}); err != nil {
		t.Fatal(err)
	}

	h264, empty := "H.264", ""
	for _, tc := range []struct {
		name, resolution, ip, version string
		refresh                       int
		codecs                        *string
		at, seen                      time.Duration
	}{
		{name: "same", resolution: "1920x1080", ip: "10.0.0.1", version: " 0.6.4 ",
			refresh: 60, codecs: &h264, at: 20 * time.Second},
		{name: "omitted", at: 40 * time.Second},
		{name: "due", at: time.Minute, seen: time.Minute},
		{name: "resolution", resolution: "3840x2160", at: 61 * time.Second, seen: 61 * time.Second},
		{name: "refresh", refresh: 144, at: 62 * time.Second, seen: 62 * time.Second},
		{name: "codecs cleared", codecs: &empty, at: 63 * time.Second, seen: 63 * time.Second},
		{name: "LAN IP", ip: "10.0.0.2", at: 64 * time.Second, seen: 64 * time.Second},
		{name: "version", version: "0.6.5", at: 65 * time.Second, seen: 65 * time.Second},
		{name: "explicit empty still unchanged", codecs: &empty, at: 66 * time.Second, seen: 65 * time.Second},
	} {
		if err := s.touchDeviceHeartbeat("owner", "pc", tc.resolution, tc.refresh, tc.codecs, tc.ip, tc.version, start.Add(tc.at)); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		device, err := s.GetDevice("owner", "pc")
		if err != nil || device.LastSeenAt != start.Add(tc.seen).Unix() || !device.AllowRemoteControl {
			t.Fatalf("%s: device = %+v, err = %v", tc.name, device, err)
		}
	}
	device, err := s.GetDevice("owner", "pc")
	if err != nil || device.Resolution != "3840x2160" || device.RefreshRate != 144 ||
		device.Codecs != "" || device.LANIP != "10.0.0.2" || device.Version != "0.6.5" {
		t.Fatalf("device = %+v, err = %v", device, err)
	}
	for _, offset := range []time.Duration{85 * time.Second, 65 * time.Second} {
		if err := s.RecordLastHeartbeat("owner", "pc", start.Add(offset)); err != nil {
			t.Fatal(err)
		}
		if got, err := s.GetDevice("owner", "pc"); err != nil || got.LastSeenAt != start.Unix()+85 {
			t.Fatalf("disconnect sample %v: %+v, %v", offset, got, err)
		}
	}
}
