package main

import (
	"strings"
	"testing"

	"xdesk/server/internal/store"
)

func androidTestRelease() catalogRelease {
	const asset = "XDesk-android-v1.2.3.apk"
	hash := strings.Repeat("a", 64)
	return catalogRelease{Tag: "v1.2.3", BuildCode: 42, Assets: []catalogAsset{
		{Name: asset, State: "uploaded", Digest: "sha256:" + hash,
			URL: "https://github.com/Zero-kit/XDesk/releases/download/v1.2.3/" + asset},
		{Name: "XDesk-android-build-42-" + hash + ".txt", State: "uploaded"},
	}}
}

func TestResolveUpdateTargetVersionedAndroidPlatform(t *testing.T) {
	release := androidTestRelease()
	apk := release.Assets[0]
	other := apk
	other.Name = "XDesk-android.apk"
	other.URL = strings.ReplaceAll(other.URL, apk.Name, other.Name)
	release.Assets = append([]catalogAsset{other}, release.Assets...)
	catalog := releaseCatalog{Schema: 1, Releases: []catalogRelease{release}}
	for _, platform := range []string{"android", "Android 14", " Android 15 ", "Android 16"} {
		target, ok := resolveUpdateTarget(catalog, "stable", platform, "")
		if !ok || target.AssetName != apk.Name || target.AssetURL != apk.URL || target.BuildCode != 42 ||
			target.SHA256 != strings.Repeat("a", 64) || target.Version != "1.2.3" {
			t.Errorf("resolve %q: asset=%q build=%d ok=%v", platform, target.AssetName, target.BuildCode, ok)
		}
	}
}

func TestResolveUpdateTargetSortedAndroidAssets(t *testing.T) {
	release := androidTestRelease()
	legacy := release.Assets[0]
	release.Assets[0].Name = "04-" + legacy.Name
	release.Assets[0].URL = strings.TrimSuffix(legacy.URL, legacy.Name) + release.Assets[0].Name
	release.Assets[1].Name = "90-" + release.Assets[1].Name
	catalog := releaseCatalog{Schema: 1, Releases: []catalogRelease{release}}
	target, ok := resolveUpdateTarget(catalog, "stable", "android", "")
	if !ok || target.AssetName != release.Assets[0].Name || target.BuildCode != 42 {
		t.Fatalf("sorted Android target: %+v, ok=%v", target, ok)
	}
	catalog.Releases[0].Assets = append(catalog.Releases[0].Assets, legacy)
	if _, ok := resolveUpdateTarget(catalog, "stable", "android", ""); ok {
		t.Fatal("accepted two Android APKs in one release")
	}
}

func TestDevicesThatMissedBridgeReceiveLegacyUpdateTask(t *testing.T) {
	bridge := androidTestRelease()
	sorted := androidTestRelease()
	sorted.Tag = "v1.2.4"
	sorted.Assets[0].Name = "04-XDesk-android-v1.2.4.apk"
	sorted.Assets[0].URL = releaseDownloadBase + sorted.Tag + "/" + sorted.Assets[0].Name
	sorted.Assets[1].Name = "90-" + sorted.Assets[1].Name
	catalog := releaseCatalog{Schema: 1, Releases: []catalogRelease{sorted, bridge}}
	for installed, want := range map[string]string{"1.2.2": "1.2.3", "1.2.3": "1.2.4", "": "1.2.3"} {
		policy := store.DeviceUpdatePolicy{Version: installed, Effective: "stable"}
		target, ok := resolveUpdateTarget(catalogForDevice(catalog, policy), "stable", "android", "")
		if !ok || target.Version != want {
			t.Fatalf("installed %q: got %q, want %q, ok=%v", installed, target.Version, want, ok)
		}
	}
}

func TestResolveUpdateTargetSkipsIncompleteVersion(t *testing.T) {
	catalog := releaseCatalog{Schema: 1, Releases: []catalogRelease{{Tag: "v2.0"}, androidTestRelease()}}
	if target, ok := resolveUpdateTarget(catalog, "stable", "android", ""); !ok || target.Version != "1.2.3" {
		t.Fatalf("incomplete tag masked valid release: %+v, ok=%v", target, ok)
	}
}

func TestResolveUpdateTargetRejectsInvalidAndroidAssets(t *testing.T) {
	r := androidTestRelease()
	if _, ok := resolveUpdateTarget(releaseCatalog{Schema: 1, Releases: []catalogRelease{r, r}}, "stable", "Android", ""); ok {
		t.Fatal("duplicate release tag must not select an arbitrary build")
	}
	for name, change := range map[string]func(*catalogRelease){
		"draft":              func(r *catalogRelease) { r.Draft = true },
		"missing build code": func(r *catalogRelease) { r.BuildCode = 0 },
		"wrong build code":   func(r *catalogRelease) { r.BuildCode++ },
		"missing apk":        func(r *catalogRelease) { r.Assets = r.Assets[1:] },
		"missing marker":     func(r *catalogRelease) { r.Assets = r.Assets[:1] },
		"duplicate apk":      func(r *catalogRelease) { r.Assets = append(r.Assets, r.Assets[0]) },
		"unfinished apk":     func(r *catalogRelease) { r.Assets[0].State = "starter" },
		"unfinished marker":  func(r *catalogRelease) { r.Assets[1].State = "starter" },
		"wrong url":          func(r *catalogRelease) { r.Assets[0].URL += "?other" },
		"missing digest":     func(r *catalogRelease) { r.Assets[0].Digest = "" },
		"wrong digest":       func(r *catalogRelease) { r.Assets[0].Digest = "sha256:" + strings.Repeat("b", 64) },
		"other apk": func(r *catalogRelease) {
			r.Assets[0].Name = "XDesk-android.apk"
			r.Assets[0].URL = releaseDownloadBase + r.Tag + "/" + r.Assets[0].Name
		},
		"ambiguous marker": func(r *catalogRelease) {
			r.Assets = append(r.Assets, catalogAsset{Name: "XDesk-android-build-42-" + strings.Repeat("b", 64) + ".txt", State: "uploaded"})
		},
		"newer marker for same apk": func(r *catalogRelease) {
			r.Assets = append(r.Assets, catalogAsset{Name: "XDesk-android-build-43-" + strings.Repeat("a", 64) + ".txt", State: "uploaded"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := androidTestRelease()
			change(&r)
			if target, ok := resolveUpdateTarget(releaseCatalog{Schema: 1, Releases: []catalogRelease{r}}, "stable", "Android 15", ""); ok {
				t.Fatalf("unexpected target: %+v", target)
			}
		})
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
