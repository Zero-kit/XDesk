package main

import (
	"strings"
	"testing"
)

func TestResolveUpdateTargetVersionedAndroidPlatform(t *testing.T) {
	const asset = "XDesk-android.apk"
	catalog := releaseCatalog{Schema: 1, Releases: []catalogRelease{{
		Tag: "v1.2.3", BuildCode: 42,
		Assets: []catalogAsset{{
			Name: asset, State: "uploaded",
			URL:    "https://github.com/Zero-kit/XDesk/releases/download/v1.2.3/" + asset,
			Digest: "sha256:" + strings.Repeat("a", 64),
		}},
	}}}
	for _, platform := range []string{"android", "Android 14", " Android 15 ", "Android 16"} {
		target, ok := resolveUpdateTarget(catalog, "stable", platform, "")
		if !ok || target.AssetName != asset || target.BuildCode != 42 {
			t.Errorf("resolve %q: asset=%q build=%d ok=%v", platform, target.AssetName, target.BuildCode, ok)
		}
	}
}

func TestUpdateAssetArchitectureMustMatchDesktop(t *testing.T) {
	for _, tc := range []struct {
		name, arch, fallback string
		want                 bool
	}{
		{"XDesk_0.6.3_aarch64.dmg", "arm64", "arm64", true},
		{"XDesk_0.6.3_aarch64.dmg", "amd64", "arm64", false},
		{"XDesk_0.6.3_x86_64.AppImage", "amd64", "amd64", true},
		{"XDesk_0.6.3_universal.dmg", "amd64", "arm64", true},
		{"XDesk_0.6.3.dmg", "amd64", "arm64", false},
	} {
		if got := matchesDesktopAssetArch(tc.name, tc.arch, tc.fallback); got != tc.want {
			t.Errorf("%s for %s: got %t, want %t", tc.name, tc.arch, got, tc.want)
		}
	}
}
