package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"xdesk/server/internal/updatesig"
)

func TestSignUpdate(t *testing.T) {
	const name, tag, build = "XDesk-android-v1.2.3.apk", "v1.2.3", "48"
	path := filepath.Join(t.TempDir(), name)
	data := []byte("synthetic apk")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	public := base64.StdEncoding.EncodeToString(pub)
	t.Setenv("XDESK_UPDATE_SIGNING_KEY", base64.StdEncoding.EncodeToString(der))
	t.Setenv("XDESK_UPDATE_PUBLIC_KEY", "")
	args := []string{tag, build, path}
	if run(args) == nil {
		t.Fatal("signed without a public key")
	}
	t.Setenv("XDESK_UPDATE_PUBLIC_KEY", public)
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path + ".ed25519")
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	sig := string(raw)
	if !updatesig.Verify(public, tag, name, build, digest, sig) {
		t.Fatal("valid signature rejected")
	}
	for _, fields := range [][5]string{
		{tag, name, build, digest, ""}, {tag, name, build, digest, sig + "!"},
		{tag, name + "x", build, digest, sig}, {tag, name, "49", digest, sig},
		{"v1.2.4", name, build, digest, sig}, {tag, name, build, fmt.Sprintf("%x", sha256.Sum256(nil)), sig},
	} {
		if updatesig.Verify(public, fields[0], fields[1], fields[2], fields[3], fields[4]) {
			t.Fatal("accepted invalid signature or metadata")
		}
	}
	t.Setenv("XDESK_UPDATE_SIGNING_KEY", "")
	if run(args) == nil {
		t.Fatal("signed with no private key")
	}
}
