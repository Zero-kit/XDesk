// Package endpointkey authenticates peers using a per-host key exchanged
// outside signaling. It never accepts a password, account or device token.
package endpointkey

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

const prefix = "xdp1_"

var ErrPairing = errors.New("endpoint pairing required or invalid")

func decode(key string) ([]byte, error) {
	if len(key) != len(prefix)+43 || !strings.HasPrefix(key, prefix) {
		return nil, ErrPairing
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(key[len(prefix):])
	if err != nil || len(b) != 32 {
		return nil, ErrPairing
	}
	return b, nil
}
func Generate() string {
	var b [32]byte
	rand.Read(b[:])
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}
func Valid(key string) bool { _, err := decode(key); return err == nil }

func derive(key, context string) ([]byte, error) {
	raw, err := decode(key)
	if err != nil {
		return nil, err
	}
	return hkdf.Key(sha256.New, raw, nil, "XDesk endpoint v1/"+context, 32)
}

func Relay(key string) ([]byte, error) { return derive(key, "relay") }

// Independent, single-invitation key. The helper never receives the device
// key. Verify the expiry at the host even if the signaling service ignores it.
func Assistance(key, id string, now time.Time) (string, error) {
	suffix, ok := strings.CutPrefix(id, "assist_")
	expiry, nonce, found := strings.Cut(suffix, "-")
	until, err := strconv.ParseInt(expiry, 10, 64)
	if !ok || !found || err != nil || len(expiry) != 10 || len(nonce) != 32 || until <= now.Unix() || until > now.Unix()+330 {
		return "", ErrPairing
	}
	for _, c := range nonce {
		if !(c >= 'a' && c <= 'f' || c >= '0' && c <= '9') {
			return "", ErrPairing
		}
	}
	k, err := derive(key, "assist")
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, k)
	mac.Write([]byte(id))
	return prefix + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Direct transports authenticate SDP (including DTLS fingerprints) or the
// QUIC certificate and private connection token before use. Different roles,
// purposes and sessions cannot exchange sealed descriptions.
func signal(key, id, kind string) (cipher.AEAD, []byte, error) {
	switch kind {
	case "rtc.offer", "rtc.answer", "quic.offer", "quic.answer", "forward.rtc.offer", "forward.rtc.answer", "forward.quic.offer", "forward.quic.answer", "forward.relay.request":
	default:
		return nil, nil, ErrPairing
	}
	if id == "" {
		return nil, nil, ErrPairing
	}
	k, err := derive(key, "signal")
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, nil, err
	}
	a, err := cipher.NewGCMWithRandomNonce(block)
	return a, []byte("XDesk signal v1/" + kind + "/" + id), err
}

type envelope struct {
	Sealed []byte `json:"sealed"`
}

func Seal(key, id, kind string, raw json.RawMessage) (json.RawMessage, error) {
	a, context, err := signal(key, id, kind)
	if err != nil || !json.Valid(raw) {
		return nil, ErrPairing
	}
	return json.Marshal(envelope{a.Seal(nil, nil, raw, context)})
}

func Open(key, id, kind string, packet json.RawMessage) (json.RawMessage, error) {
	a, context, err := signal(key, id, kind)
	var e envelope
	if err != nil || json.Unmarshal(packet, &e) != nil || len(e.Sealed) < a.Overhead() {
		return nil, ErrPairing
	}
	raw, err := a.Open(nil, nil, e.Sealed, context)
	if err != nil || !json.Valid(raw) {
		return nil, ErrPairing
	}
	return raw, nil
}
