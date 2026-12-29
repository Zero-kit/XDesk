//go:build windows

package winservice

import (
	"bytes"
	"strings"
	"testing"

	"xdesk/server/internal/endpointkey"
)

func TestPairedCredentialRequiresDPAPI(t *testing.T) {
	key := endpointkey.Generate()
	value := packServiceCredential("device.grant.fixture", key)
	if _, _, err := decodeServiceCredential([]byte(value)); err == nil {
		t.Fatal("paired credential accepted in legacy format")
	}
	sealed, err := sealServiceCredential(value)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte(key)) {
		t.Fatal("pairing key not protected")
	}
	if decoded, legacy, err := decodeServiceCredential(sealed); err != nil || legacy || decoded != value {
		t.Fatalf("paired credential did not round-trip: legacy=%t, error=%v", legacy, err)
	}
}

func TestWindowsServiceCredentialDPAPI(t *testing.T) {
	token := strings.Repeat("x", serviceCredentialMaxBytes)
	sealed, err := sealServiceCredential(token)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(sealed, []byte(serviceCredentialV1)) || bytes.Contains(sealed, []byte(token)) {
		t.Fatal("credential was not sealed")
	}
	if opened, legacy, err := decodeServiceCredential(sealed); err != nil || legacy || opened != token {
		t.Fatalf("protected credential did not round-trip: legacy=%t, error=%v", legacy, err)
	}
	if opened, legacy, err := decodeServiceCredential([]byte(token)); err != nil || !legacy || opened != token {
		t.Fatalf("legacy credential not recognized: legacy=%t, error=%v", legacy, err)
	}
	sealed[len(sealed)-1] ^= 1
	if _, legacy, err := decodeServiceCredential(sealed); err == nil || legacy {
		t.Fatal("tampered credential accepted")
	}
}
