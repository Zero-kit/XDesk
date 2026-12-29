package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"xdesk/server/internal/store"
)

func (m *Manager) factorCipher() (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte("xdesk/totp/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (m *Manager) sealFactor(key, context string) (string, error) {
	c, err := m.factorCipher()
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(c.Seal(nil, nil, []byte(key), []byte(context))), nil
}
func (m *Manager) openFactor(sealed, context string) (string, error) {
	c, err := m.factorCipher()
	if err != nil {
		return "", err
	}
	blob, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	key, err := c.Open(nil, nil, blob, []byte(context))
	return string(key), err
}

type enrollment struct {
	Key     string
	Expires int64
}

func (m *Manager) BeginFactor(claims Claims) (string, string, error) {
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "XDesk", AccountName: claims.Username, SecretSize: 20})
	if err != nil {
		return "", "", err
	}
	data, err := json.Marshal(enrollment{key.Secret(), time.Now().Add(5 * time.Minute).Unix()})
	if err != nil {
		return "", "", err
	}
	ticket, err := m.sealFactor(string(data), "setup:"+claims.SessionID)
	return key.Secret(), ticket, err
}
func matchStep(key, code string, after int64) int64 {
	if len(code) != 6 {
		return -1
	}
	now := time.Now().Unix() / 30
	for _, step := range []int64{now, now - 1, now + 1} {
		if step <= after {
			continue
		}
		ok, err := totp.ValidateCustom(code, key, time.Unix(step*30, 0), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err == nil && ok {
			return step
		}
	}
	return -1
}

func (m *Manager) ConfirmFactor(claims Claims, ticket, code string) (store.SecondFactor, []string, error) {
	var f store.SecondFactor
	var e enrollment
	raw, err := m.openFactor(ticket, "setup:"+claims.SessionID)
	if err != nil || json.Unmarshal([]byte(raw), &e) != nil || e.Expires <= time.Now().Unix() {
		return f, nil, errors.New("expired enrollment")
	}
	f.LastStep = matchStep(e.Key, code, 0)
	if f.LastStep < 0 {
		return f, nil, errors.New("invalid code")
	}
	f.Sealed, err = m.sealFactor(e.Key, "user:"+claims.UserID)
	if err != nil {
		return f, nil, err
	}
	codes := make([]string, 8)
	hashes := make([]string, len(codes))
	for i := range codes {
		codes[i] = RandomID("")
		hashes[i] = HashToken(codes[i])
	}
	f.Recovery = strings.Join(hashes, ",")
	return f, codes, nil
}

func (m *Manager) VerifyFactor(uid string, f store.SecondFactor, code string) (store.SecondFactor, bool) {
	code = strings.TrimSpace(code)
	if len(code) == 24 {
		hashes := strings.Split(f.Recovery, ",")
		if i := slices.Index(hashes, HashToken(strings.ToLower(code))); i >= 0 {
			f.Recovery = strings.Join(slices.Delete(hashes, i, i+1), ",")
			return f, true
		}
	}
	key, err := m.openFactor(f.Sealed, "user:"+uid)
	if err != nil {
		return f, false
	}
	step := matchStep(key, code, f.LastStep)
	if step < 0 {
		return f, false
	}
	f.LastStep = step
	return f, true
}
