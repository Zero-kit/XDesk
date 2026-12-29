package relaywire

import (
	"bytes"
	"testing"
)

func pair(t *testing.T, otherID, secret string) (*Session, *Session) {
	t.Helper()
	a, _ := New(true)
	b, _ := New(false)
	ah, bh := a.Hello(), b.Hello()
	if a.Accept(bh, "s", "invite") != nil || b.Accept(ah, otherID, secret) != nil {
		t.Fatal("ECDH")
	}
	return a, b
}
func TestRelayRecords(t *testing.T) {
	a, b := pair(t, "s", "invite")
	proof, _ := a.Proof()
	if b.Verify(proof) != nil || b.Verify(proof) == nil {
		t.Fatal("proof replay")
	}
	for _, msg := range [][]byte{[]byte("\x03private tool data"), []byte("\x04private input"), []byte("\x02private audio"), []byte("\x01private video")} {
		rec, err := a.Seal(msg)
		if err != nil || bytes.Contains(rec, msg[1:]) || !Valid(rec) {
			t.Fatal("invalid envelope")
		}
		changed := bytes.Clone(rec)
		changed[len(changed)-1] ^= 1
		if _, err = b.Open(changed); err == nil {
			t.Fatal("accepted modified packet")
		}
		if plain, err := b.Open(rec); err != nil || !bytes.Equal(plain, msg) {
			t.Fatal("open failed")
		}
		if _, err = b.Open(rec); err == nil {
			t.Fatal("replay")
		}
	}
	if _, err := b.Open([]byte("\x03plaintext")); err == nil {
		t.Fatal("downgrade")
	}
}
func TestRelayBindingAndDrop(t *testing.T) {
	for _, v := range [][2]string{{"other", "invite"}, {"s", "wrong"}} {
		a, b := pair(t, v[0], v[1])
		proof, _ := a.Proof()
		if b.Verify(proof) == nil {
			t.Fatal("other context accepted")
		}
	}
	a, b := pair(t, "s", "invite")
	a.Seal([]byte("\x01drop frame"))
	frame, _ := a.Seal([]byte("\x01next frame"))
	if _, err := b.Open(frame); err != nil {
		t.Fatal(err)
	}
	a.Seal([]byte("\x03first"))
	command, _ := a.Seal([]byte("\x03second"))
	if _, err := b.Open(command); err == nil {
		t.Fatal("control gap")
	}
}
