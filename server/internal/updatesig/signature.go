// Package updatesig defines the detached signature shared by the release
// signer and Android. The desktop verifier uses the same signed bytes.
package updatesig

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
)

var tagPattern = regexp.MustCompile(`^v[0-9][0-9a-zA-Z.-]*$`)
var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
var buildPattern = regexp.MustCompile(`^[1-9][0-9]*(-[1-9][0-9]*)?$`)

// Message binds the binary digest to its tag, exact asset name and build
// identity. Android uses versionCode, desktop uses run_id-run_attempt.
func Message(tag, name, build, digest string) []byte {
	if !tagPattern.MatchString(tag) || !namePattern.MatchString(name) || !buildPattern.MatchString(build) ||
		len(digest) != 64 || strings.ToLower(digest) != digest {
		return nil
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return nil
	}
	return []byte("XDesk-Update-v1\n" + tag + "\n" + name + "\n" + build + "\n" + digest + "\n")
}

func Verify(publicKey, tag, name, build, digest, sidecar string) bool {
	id, encoded, ok := strings.Cut(sidecar, "\n")
	if !ok || id != build || len(encoded) != 88 || len(publicKey) != 44 {
		return false
	}
	key, err := base64.StdEncoding.Strict().DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(encoded)
	message := Message(tag, name, build, digest)
	return err == nil && message != nil && ed25519.Verify(key, message, sig)
}
