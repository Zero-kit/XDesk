package endpointkey

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
)

const accountLabel = "XDesk account pairing v1/"

// The account server authorizes the recipient. The online host wraps its
// endpoint key directly for a fresh controller key, never for a login token.
func accountPublicKey(value string) *rsa.PublicKey {
	if len(value) != 392 {
		return nil
	}
	der, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(der) != 294 {
		return nil
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	key, ok := parsed.(*rsa.PublicKey)
	if err != nil || !ok || key.N.BitLen() != 2048 || key.E != 65537 {
		return nil
	}
	return key
}

func ValidAccountPublicKey(value string) bool { return accountPublicKey(value) != nil }

func AccountRequestID(id string) bool {
	nonce, ok := strings.CutPrefix(id, "pair_")
	if !ok || len(nonce) != 24 {
		return false
	}
	_, err := hex.DecodeString(nonce)
	return err == nil
}

func SealAccountPairing(key, deviceID string, payload json.RawMessage) (json.RawMessage, error) {
	var request struct {
		PublicKey string `json:"public_key"`
	}
	if !Valid(key) || deviceID == "" || len(payload) > 1024 || json.Unmarshal(payload, &request) != nil {
		return nil, ErrPairing
	}
	pub := accountPublicKey(request.PublicKey)
	if pub == nil {
		return nil, ErrPairing
	}
	encrypted, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, []byte(key), []byte(accountLabel+deviceID))
	if err != nil {
		return nil, ErrPairing
	}
	return json.Marshal(envelope{Sealed: encrypted})
}

// ReceiveAccountKey uses a fresh recipient key for each connection. Only the
// public request and the host's sealed response pass through exchange.
func ReceiveAccountKey(deviceID string, exchange func(json.RawMessage) (json.RawMessage, error)) (string, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	pub, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return "", err
	}
	request, err := json.Marshal(map[string][]byte{"public_key": pub})
	if err != nil {
		return "", err
	}
	packet, err := exchange(request)
	if err != nil {
		return "", err
	}
	var res envelope
	if json.Unmarshal(packet, &res) != nil || len(res.Sealed) != priv.Size() {
		return "", ErrPairing
	}
	raw, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, res.Sealed, []byte(accountLabel+deviceID))
	if err != nil || !Valid(string(raw)) {
		return "", ErrPairing
	}
	return string(raw), nil
}
