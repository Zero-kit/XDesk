package store

import "testing"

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
