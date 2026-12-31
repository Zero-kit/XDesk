package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/mod/semver"
)

type desktopInstaller struct {
	Name   string `json:"name"`
	OS     string `json:"os"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	info   os.FileInfo
}

type installerStore struct {
	version  string
	dir      string
	local    []desktopInstaller
	official *officialInstallers
}

var desktopFilename = regexp.MustCompile(`(?i)^xdesk[-_a-z0-9.]{0,148}(-setup\.exe|\.msi|\.dmg|\.deb|\.rpm|\.AppImage)$`)
var rpmRelease = regexp.MustCompile(`(?i)^[0-9]+\.[a-z0-9_]+\.rpm$`)

func installerOS(name, version string) string {
	prefix, plain, sorted := strings.Cut(name, "-")
	switch prefix {
	case "01", "02", "03":
		if sorted {
			name = plain
		}
	default:
		prefix = ""
	}
	m := desktopFilename.FindStringSubmatch(name)
	if m == nil || version == "" {
		return ""
	}
	// Use the same exact version boundary for local files and release assets.
	// A plain "XDesk-1.2.3-" prefix would also accept a 1.2.3-rc.1 RPM.
	suffix := name[len("XDesk"):]
	if !strings.HasPrefix(suffix, "_"+version+"_") {
		release, ok := strings.CutPrefix(suffix, "-"+version+"-")
		if !ok || !rpmRelease.MatchString(release) {
			return ""
		}
	}
	var wantPrefix, platform string
	switch strings.ToLower(m[1]) {
	case "-setup.exe", ".msi":
		wantPrefix, platform = "01", "Windows"
	case ".dmg":
		wantPrefix, platform = "02", "macOS"
	default:
		wantPrefix, platform = "03", "Linux"
	}
	if prefix != "" && prefix != wantPrefix {
		return ""
	}
	return platform
}

// Administrators publish a dedicated version directory and a checksum list.
// Never expose a directory tree or accept a filename as a filesystem path.
func newInstallerStore(base, version string) installerStore {
	p := installerStore{version: strings.TrimPrefix(version, "v"), official: &officialInstallers{}}
	if base == "" {
		return p
	}
	p.dir = filepath.Join(base, p.version)
	if semver.Canonical("v"+p.version) != "v"+p.version {
		return p
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		log.Printf("[installers] local directory unavailable: %v", err)
		return p
	}
	defer root.Close()
	d, err := root.Lstat(p.version)
	if err != nil || !d.IsDir() {
		log.Printf("[installers] no directory for %s", p.version)
		return p
	}
	folder, err := root.OpenRoot(p.version)
	if err != nil {
		return p
	}
	defer folder.Close()
	entries := map[string]string{}
	for _, list := range []string{"SHA256SUMS", "SHA256SUMS-windows.txt", "SHA256SUMS-macos.txt", "SHA256SUMS-linux.txt",
		"90-SHA256SUMS-windows.txt", "90-SHA256SUMS-macos.txt", "90-SHA256SUMS-linux.txt"} {
		stat, err := folder.Lstat(list)
		if err != nil || !stat.Mode().IsRegular() || stat.Size() > 64<<10 {
			continue
		}
		file, err := folder.Open(list)
		if err != nil {
			continue
		}
		scan := bufio.NewScanner(file)
		for scan.Scan() {
			digest, name, ok := strings.Cut(scan.Text(), "  ")
			if !ok || len(digest) != 64 || installerOS(name, p.version) == "" {
				continue
			}
			if _, err := hex.DecodeString(digest); err != nil {
				continue
			}
			if old, found := entries[name]; found && old != strings.ToLower(digest) {
				entries[name] = ""
			} else {
				entries[name] = strings.ToLower(digest)
			}
		}
		file.Close()
	}
	for name, want := range entries {
		info, err := folder.Lstat(name)
		if want == "" || err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			continue
		}
		file, err := folder.Open(name)
		if err != nil {
			continue
		}
		sum := sha256.New()
		n, err := io.Copy(sum, file)
		file.Close()
		if err != nil || n != info.Size() || hex.EncodeToString(sum.Sum(nil)) != want {
			log.Printf("[installers] ignoring checksum mismatch: %s", name)
			continue
		}
		p.local = append(p.local, desktopInstaller{Name: name, OS: installerOS(name, p.version), Size: n, SHA256: want, info: info})
	}
	sort.Slice(p.local, func(i, j int) bool { return p.local[i].Name < p.local[j].Name })
	log.Printf("[installers] %d verified local desktop packages for %s", len(p.local), p.version)
	return p
}

// Verify the same file is still present when listing and downloading. Publish
// replacements atomically and restart the server to load a new checksum list.
func (p *installerStore) open(a desktopInstaller) *os.File {
	root, err := os.OpenRoot(p.dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	info, err := root.Lstat(a.Name)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(a.info, info) {
		return nil
	}
	file, err := root.Open(a.Name)
	if err != nil {
		return nil
	}
	info, err = file.Stat()
	if err != nil || !os.SameFile(a.info, info) || info.Size() != a.Size || !info.ModTime().Equal(a.info.ModTime()) {
		file.Close()
		return nil
	}
	return file
}

func (s *Server) handleInstallers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := &s.installers
	files := []desktopInstaller{}
	source := "local"
	if p.dir != "" {
		for _, a := range p.local {
			if f := p.open(a); f != nil {
				f.Close()
				files = append(files, a)
			}
		}
	} else {
		source = "official"
		available, err := s.checkedOfficialInstallers(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadGateway, "installer_check_failed")
			return
		}
		files = append(files, available...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": p.version, "source": source, "installers": files})
}

func (s *Server) handleInstallerDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	p := &s.installers
	name := r.PathValue("name")
	if r.PathValue("version") != p.version || installerOS(name, p.version) == "" {
		http.NotFound(w, r)
		return
	}
	if p.dir == "" {
		files, err := s.checkedOfficialInstallers(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadGateway, "installer_check_failed")
			return
		}
		for _, a := range files {
			if a.Name == name {
				http.Redirect(w, r, releaseDownloadBase+"v"+p.version+"/"+a.Name, http.StatusFound)
				return
			}
		}
	}
	for _, a := range p.local {
		if a.Name != name {
			continue
		}
		f := p.open(a)
		if f == nil {
			break
		}
		defer f.Close()
		w.Header().Set("Content-Disposition", `attachment; filename="`+a.Name+`"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("ETag", `"`+a.SHA256+`"`)
		http.ServeContent(w, r, a.Name, a.info.ModTime(), f)
		return
	}
	http.NotFound(w, r)
}
