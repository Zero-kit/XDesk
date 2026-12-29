// Sign local build outputs before uploading anything to the release draft.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"xdesk/server/internal/updatesig"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	raw, err := base64.StdEncoding.DecodeString(os.Getenv("XDESK_UPDATE_SIGNING_KEY"))
	if err != nil {
		return errors.New("invalid base64 XDESK_UPDATE_SIGNING_KEY")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(raw)
	key, ok := parsed.(ed25519.PrivateKey)
	if err != nil || !ok {
		return errors.New("XDESK_UPDATE_SIGNING_KEY must hold a base64 Ed25519 PKCS#8 private key")
	}
	public := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	if len(args) == 1 && args[0] == "--public-key" {
		fmt.Println(public)
		return nil
	}
	if public != os.Getenv("XDESK_UPDATE_PUBLIC_KEY") {
		return errors.New("XDESK_UPDATE_PUBLIC_KEY is missing or does not match the signing key")
	}
	if len(args) < 3 {
		return errors.New("usage: xdesk-sign-update TAG BUILD_ID INSTALLER...")
	}
	for _, path := range args[2:] {
		if err := sign(key, public, args[0], args[1], path); err != nil {
			return err
		}
	}
	return nil
}

func sign(key ed25519.PrivateKey, public, tag, build, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	h := sha256.New()
	if _, err = io.Copy(h, file); err != nil {
		return err
	}
	digest := hex.EncodeToString(h.Sum(nil))
	name := filepath.Base(path)
	message := updatesig.Message(tag, name, build, digest)
	if message == nil {
		return fmt.Errorf("invalid update metadata for %q", name)
	}
	signature := build + "\n" + base64.StdEncoding.EncodeToString(ed25519.Sign(key, message))
	if !updatesig.Verify(public, tag, name, build, digest, signature) {
		return errors.New("update signature failed self-check")
	}
	return os.WriteFile(path+".ed25519", []byte(signature), 0644)
}
