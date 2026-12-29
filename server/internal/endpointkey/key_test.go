package endpointkey

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

const fixture = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"

func TestPairing(t *testing.T) {
	for _, s := range []string{"", "xdh1.a.b", fixture + "=", fixture[:47] + "9", strings.ToUpper(fixture)} {
		if Valid(s) {
			t.Fatal("accepted invalid pairing key")
		}
	}
	plain := []byte(`{"auth_token":"private","sdp":"private"}`)
	frame, err := Seal(fixture, "s", "rtc.offer", plain)
	if err != nil || bytes.Contains(frame, []byte("private")) {
		t.Fatal("description not sealed")
	}
	raw, err := Open(fixture, "s", "rtc.offer", frame)
	if err != nil || !bytes.Equal(raw, plain) {
		t.Fatal("description failed")
	}
	for _, v := range [][3]string{{fixture, "s", "rtc.answer"}, {fixture, "s", "forward.rtc.offer"}, {fixture, "s", "quic.offer"}, {fixture, "other", "rtc.offer"}, {"xdp1_B" + fixture[6:], "s", "rtc.offer"}} {
		if _, err := Open(v[0], v[1], v[2], frame); err == nil {
			t.Fatal("wrong endpoint or context")
		}
	}
	if _, err := Open(fixture, "s", "rtc.offer", plain); err == nil {
		t.Fatal("unsealed description")
	}
}
func TestInvitation(t *testing.T) {
	id := "assist_1800000000-0123456789abcdef0123456789abcdef"
	k, err := Assistance(fixture, id, time.Unix(1799999750, 0))
	if err != nil || k != "xdp1_vQlb0utwcQDskpx8Upa5w_CAr8S189X-XAyTLnD2H9Y" || !Valid(k) {
		t.Fatal("invitation")
	}
	for _, ts := range []int64{1799999000, 1800000000, 1800000001} {
		if _, err := Assistance(fixture, id, time.Unix(ts, 0)); err == nil {
			t.Fatal("bad lifetime")
		}
	}
}
