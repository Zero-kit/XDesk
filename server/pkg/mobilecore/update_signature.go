package mobilecore

import (
	"strconv"

	"xdesk/server/internal/updatesig"
)

// VerifyApkSignature uses Go's standard Ed25519 implementation on every
// supported Android API level. Only the compiled Android public key is trusted.
func VerifyApkSignature(publicKey, tag, name string, versionCode int, digest, signature string) bool {
	legacyName := "XDesk-android-" + tag + ".apk"
	return versionCode > 0 && (name == legacyName || name == "04-"+legacyName) &&
		updatesig.Verify(publicKey, tag, name, strconv.Itoa(versionCode), digest, signature)
}
