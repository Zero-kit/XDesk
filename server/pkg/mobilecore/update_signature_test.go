package mobilecore

import (
	"crypto/ed25519"
	"encoding/base64"
	"testing"

	"xdesk/server/internal/updatesig"
)

func TestVerifyApkSignature(t *testing.T) {
	const public = "bYq3zaZup7+Y3rxdky/YAfDVQLVXuSq30RdUh8zrA14="
	const sidecar = "48\nH6aLfQfDjzv0KO/GAb7yqzau6BJw00Kc3wMihMzyK0qGjNYRtSiIjGXmskkAWYIUAQ/k6uD7MbJAEozIwURnDg=="
	const name, tag = "XDesk-android-v1.2.3.apk", "v1.2.3"
	const digest = "af9600f85fd2643ea0b083015aa75f922cb97362c9279c57ed996b93407d223f"
	if !VerifyApkSignature(public, tag, name, 48, digest, sidecar) {
		t.Fatal("rejected signed APK")
	}
	if VerifyApkSignature("", tag, name, 48, digest, sidecar) ||
		VerifyApkSignature(public, tag, name, 48, digest, "") ||
		VerifyApkSignature(public, tag, name, 49, digest, sidecar) ||
		VerifyApkSignature(public, tag, name+".bak", 48, digest, sidecar) ||
		VerifyApkSignature(public, tag, name, 48, "0"+digest[1:], sidecar) {
		t.Fatal("accepted mismatched APK metadata")
	}
}

func TestVerifySortedApkSignatureBindsPublishedName(t *testing.T) {
	const tag, legacy = "v1.2.3", "XDesk-android-v1.2.3.apk"
	const name, digest = "04-" + legacy, "af9600f85fd2643ea0b083015aa75f922cb97362c9279c57ed996b93407d223f"
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	public := base64.StdEncoding.EncodeToString(pub)
	signature := "48\n" + base64.StdEncoding.EncodeToString(ed25519.Sign(key, updatesig.Message(tag, name, "48", digest)))
	if !VerifyApkSignature(public, tag, name, 48, digest, signature) {
		t.Fatal("rejected a signature bound to the sorted APK name")
	}
	if VerifyApkSignature(public, tag, legacy, 48, digest, signature) {
		t.Fatal("accepted the same signature for a differently named asset")
	}
}
