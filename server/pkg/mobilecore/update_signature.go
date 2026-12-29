package mobilecore

import (
	"strconv"

	"xdesk/server/internal/updatesig"
)

// VerifyApkSignature uses Go's standard Ed25519 implementation on every
// supported Android API level. Only the compiled Android public key is trusted.
func VerifyApkSignature(publicKey, tag, name string, versionCode int, digest, signature string) bool {
	return versionCode > 0 && name == "XDesk-android-"+tag+".apk" &&
		updatesig.Verify(publicKey, tag, name, strconv.Itoa(versionCode), digest, signature)
}
