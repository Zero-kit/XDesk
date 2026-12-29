//go:build windows

package hostagent

import (
	"bytes"
	"strings"
	"testing"
)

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
