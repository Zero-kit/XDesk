package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicInstallers(t *testing.T) {
	base := t.TempDir()
	version := "0.6.4-dev.3"
	dir := filepath.Join(base, version)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := "XDesk_" + version + "_aarch64.dmg"
	data := "synthetic package contents"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var sums strings.Builder
	for _, file := range []string{name, "XDesk_0.6.4_x64-setup.exe", "XDesk_" + version + "_x64.msi", "XDesk_" + version + "_amd64.deb", "XDesk_" + version + "_x64.AppImage", "unlisted.db"} {
		fmt.Fprintf(&sums, "%s  %s\n", digest, file)
		write(file, data)
	}
	write("XDesk_"+version+"_x64.msi", "changed")
	write("XDesk_"+version+"_amd64.deb", "")
	write("XDesk_"+version+"_x64-setup.exe", data)
	link := "XDesk_" + version + "_arm64.dmg"
	if err := os.Symlink(name, filepath.Join(dir, link)); err == nil {
		fmt.Fprintf(&sums, "%s  %s\n", digest, link)
	}
	fmt.Fprintf(&sums, "%064d  XDesk_%s_x64.AppImage\n", 0, version)
	write("SHA256SUMS-macos.txt", sums.String())
	srv := newTestServer(t)
	srv.installers = newInstallerStore(base, version)
	request := func(method, path, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://example.test/api/installers"+path, nil)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}
	list := request("GET", "", "")
	var catalog struct {
		Version, Source string
		Installers      []desktopInstaller
	}
	if list.Code != 200 || json.Unmarshal(list.Body.Bytes(), &catalog) != nil || catalog.Version != version || catalog.Source != "local" || len(catalog.Installers) != 1 || catalog.Installers[0].SHA256 != digest || catalog.Installers[0].OS != "macOS" || strings.Contains(list.Body.String(), base) {
		t.Fatalf("inventory %d %s", list.Code, list.Body.String())
	}
	path := "/" + version + "/" + name
	head := request("HEAD", path, "")
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != fmt.Sprint(len(data)) {
		t.Fatalf("HEAD %d %v", head.Code, head.Header())
	}
	w := request("GET", path, "")
	if w.Code != 200 || w.Body.String() != data || w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatal("unexpected download")
	}
	if w := request("GET", path, "bytes=0-3"); w.Code != 206 || w.Body.String() != data[:4] {
		t.Fatal("invalid range")
	}
	for _, path := range []string{"/0.6.4/" + name, "/" + version + "/SHA256SUMS-macos.txt", "/" + version + "/XDesk_" + version + "_x64-setup.exe", "/" + version + "/" + link} {
		if w := request("GET", path, ""); w.Code != 404 {
			t.Fatalf("served undeclared file %s: %d", path, w.Code)
		}
	}
	if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, "retired")); err != nil {
		t.Fatal(err)
	}
	write(name, data)
	if request("GET", path, "").Code != 404 || !strings.Contains(request("GET", "", "").Body.String(), `"installers":[]`) {
		t.Error("package replaced after preflight remained available")
	}
}

func TestInstallerVersions(t *testing.T) {
	for _, tc := range []struct{ name, version, os string }{
		{"XDesk_0.6.4_x64_en-US.msi", "0.6.4", "Windows"},
		{"xdesk_0.6.4_amd64.deb", "0.6.4", "Linux"},
		{"XDesk-0.6.4-1.x86_64.rpm", "0.6.4", "Linux"},
		{"XDesk-0.6.4-dev.3-1.x86_64.rpm", "0.6.4-dev.3", "Linux"},
		{"XDesk-0.6.4-dev.3-1.x86_64.rpm", "0.6.4", ""},
		{"XDesk_0.6.4-dev.30_arm64.dmg", "0.6.4-dev.3", ""},
		{"XDesk_0.6.4-dev.3_arm64.dmg", "0.6.4", ""},
	} {
		if got := installerOS(tc.name, tc.version); got != tc.os {
			t.Errorf("%s with %s: got %q, want %q", tc.name, tc.version, got, tc.os)
		}
	}
}

func TestOfficialInstallerChecks(t *testing.T) {
	const tag = "v0.6.4"
	good := catalogAsset{Name: "XDesk_0.6.4_x64-setup.exe", State: "uploaded", Digest: "sha256:" + strings.Repeat("a", 64), Size: 123}
	good.URL = releaseDownloadBase + tag + "/" + good.Name
	server := catalogAsset{Name: "xdesk-server-windows-amd64.exe", State: "uploaded", Digest: good.Digest, Size: 123}
	server.URL = releaseDownloadBase + tag + "/" + server.Name
	wrong, empty, incomplete, missing, other := good, good, good, good, good
	wrong.URL = "https://other.test/file"
	empty.Size = 0
	incomplete.State = "new"
	missing.Digest = ""
	other.Name = "XDesk_0.6.4_arm64.deb"
	other.URL = releaseDownloadBase + tag + "/" + other.Name
	stale := good
	stale.Name = "XDesk_0.6.3_x64-setup.exe"
	stale.URL = releaseDownloadBase + tag + "/" + stale.Name
	rel := catalogRelease{Tag: tag, Assets: []catalogAsset{server, wrong, empty, incomplete, missing, stale, good, other}}
	var count atomic.Int32
	files, err := checkReleaseFiles(t.Context(), rel, func(_ context.Context, a catalogAsset) bool { count.Add(1); return a.Name == good.Name })
	if err != nil || len(files) != 1 || files[0].OS != "Windows" || count.Load() != 2 {
		t.Fatalf("results %+v %d %v", files, count.Load(), err)
	}
	if _, err := checkReleaseFiles(t.Context(), rel, func(context.Context, catalogAsset) bool { return false }); err == nil {
		t.Error("failed public checks were ignored")
	}
	srv := newTestServer(t)
	srv.installers = newInstallerStore("", "0.6.4")
	ready := make(chan struct{})
	close(ready)
	srv.releases.channels = map[string]*releaseFetch{"stable": {ready: ready, expires: time.Now().Add(time.Minute), catalog: releaseCatalog{Schema: 1, Releases: []catalogRelease{{Tag: "v0.6.5", Assets: rel.Assets}, {Tag: tag, Draft: true, Assets: rel.Assets}}}}}
	list, err := srv.checkedOfficialInstallers(t.Context())
	if err != nil || len(list) != 0 {
		t.Fatal("fell through to a different release")
	}
	srv.installers.official.current = &installerCheck{ready: ready, expires: time.Now().Add(time.Minute), files: files}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/api/installers/0.6.4/"+good.Name, nil))
	if w.Code != 302 || w.Header().Get("Location") != good.URL || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("wrong official destination")
	}
	for _, raw := range []string{"https://other.test/", "http://objects.githubusercontent.com/file", "https://release-assets.githubusercontent.com:9999/file"} {
		u, _ := url.Parse(raw)
		if allowAssetRedirect(&http.Request{URL: u}, nil) == nil {
			t.Fatal("unapproved redirect")
		}
	}
}
