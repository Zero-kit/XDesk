package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

type releaseCatalog struct {
	Schema   int              `json:"schema"`
	Releases []catalogRelease `json:"releases"`
}

type catalogRelease struct {
	Tag             string         `json:"tag_name"`
	Notes           string         `json:"notes,omitempty"`
	PublishedAt     string         `json:"published_at,omitempty"`
	Important       bool           `json:"important,omitempty"`
	ImportantReason string         `json:"important_reason,omitempty"`
	Draft           bool           `json:"draft"`
	Preview         bool           `json:"prerelease"`
	BuildCode       int            `json:"android_version_code"`
	Assets          []catalogAsset `json:"assets"`
}

type catalogAsset struct {
	Name      string `json:"name"`
	Size      int64  `json:"size,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	BuildID   string `json:"build_id,omitempty"`
	URL       string `json:"browser_download_url"`
	State     string `json:"state"`
	Digest    string `json:"digest"`
}

const releaseDownloadBase = "https://github.com/Zero-kit/XDesk/releases/download/"

var androidBuildMarker = regexp.MustCompile(`^(?:90-)?XDesk-android-build-([1-9][0-9]*)-([a-f0-9]{64})\.txt$`)

func resolveAndroidTarget(release catalogRelease, target store.UpdateTask) (store.UpdateTask, bool) {
	if release.Tag == "" || semver.Canonical(release.Tag) != release.Tag || release.BuildCode <= 0 || release.BuildCode > 1<<31-1 {
		return target, false
	}
	legacyName := "XDesk-android-" + release.Tag + ".apk"
	var apk catalogAsset
	for _, asset := range release.Assets {
		if asset.State == "uploaded" && (asset.Name == legacyName || asset.Name == "04-"+legacyName) {
			if apk.Name != "" {
				return target, false
			}
			apk = asset
		}
	}
	if apk.Name == "" || apk.URL != releaseDownloadBase+release.Tag+"/"+apk.Name {
		return target, false
	}

	// The publisher records the highest build whose marker matches this exact APK.
	// Keep the manifest digest mandatory for remotely scheduled installations.
	var highest int
	for _, asset := range release.Assets {
		if asset.State != "uploaded" {
			continue
		}
		marker := androidBuildMarker.FindStringSubmatch(asset.Name)
		if marker == nil {
			continue
		}
		code, err := strconv.ParseInt(marker[1], 10, 32)
		if err != nil {
			return target, false
		}
		if apk.Digest == "sha256:"+marker[2] {
			highest = max(highest, int(code))
		} else if int(code) == release.BuildCode {
			return target, false
		}
	}
	if highest != release.BuildCode {
		return target, false
	}
	target.BuildCode = highest
	target.AssetName, target.AssetURL, target.SHA256 = apk.Name, apk.URL, strings.TrimPrefix(apk.Digest, "sha256:")
	return target, true
}

// A batch of installations shares one short-lived manifest per channel.
// Waiters may cancel independently. Only the official catalog fetch is shared.
type releaseCache struct {
	mu       sync.Mutex
	channels map[string]*releaseFetch
}

type releaseFetch struct {
	ready   chan struct{}
	catalog releaseCatalog
	expires time.Time
	err     error
}

func (c *releaseCache) get(ctx context.Context, channel string, fetch func(context.Context, string) (releaseCatalog, error)) (releaseCatalog, error) {
	if !store.ValidUpdateChannel(channel) {
		return releaseCatalog{}, store.ErrInvalidUpdatePolicy
	}
	c.mu.Lock()
	if c.channels == nil {
		c.channels = make(map[string]*releaseFetch)
	}
	f := c.channels[channel]
	if f == nil || (!f.expires.IsZero() && time.Now().After(f.expires)) {
		f = &releaseFetch{ready: make(chan struct{})}
		c.channels[channel] = f
		go func() {
			fetchCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			catalog, err := fetch(fetchCtx, channel)
			c.mu.Lock()
			f.catalog, f.err = catalog, err
			if err != nil {
				delete(c.channels, channel)
			} else {
				f.expires = time.Now().Add(10 * time.Second)
			}
			close(f.ready)
			c.mu.Unlock()
		}()
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return releaseCatalog{}, ctx.Err()
	case <-f.ready:
		if err := ctx.Err(); err != nil {
			return releaseCatalog{}, err
		}
		return f.catalog, f.err
	}
}

func loadReleaseCatalog(ctx context.Context, channel string) (releaseCatalog, error) {
	var catalog releaseCatalog
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(prefix string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"https://zero-kit.github.io/XDesk/"+prefix+channel+".json", nil)
		if err != nil {
			return nil, err
		}
		return client.Do(req)
	}
	resp, err := get("manifest-v2-")
	if err != nil {
		return catalog, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		resp, err = get("manifest-")
		if err != nil {
			return catalog, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return catalog, errors.New("release catalog unavailable")
	}
	const maxSize = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil || len(data) > maxSize || json.Unmarshal(data, &catalog) != nil || catalog.Schema != 1 {
		return releaseCatalog{}, errors.New("invalid release catalog")
	}
	return catalog, nil
}

// Browser checks share the same fixed upstream and cache as update tasks.
// The browser's session credentials never leave the XDesk origin.
func (s *Server) handleReleaseCatalog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	channel := r.PathValue("channel")
	if !store.ValidUpdateChannel(channel) {
		writeErr(w, http.StatusBadRequest, "invalid_update_policy")
		return
	}
	catalog, err := s.releases.get(r.Context(), channel, loadReleaseCatalog)
	if err != nil || catalog.Schema != 1 {
		writeErr(w, http.StatusBadGateway, "update_catalog_unavailable")
		return
	}
	releases := make([]catalogRelease, 0, len(catalog.Releases))
	for _, rel := range catalog.Releases {
		if rel.Draft || !store.ValidUpdateTag(rel.Tag) ||
			(channel == "stable" && (rel.Preview || semver.Prerelease(rel.Tag) != "")) {
			continue
		}
		releases = append(releases, rel)
	}
	writeJSON(w, http.StatusOK, releaseCatalog{Schema: 1, Releases: releases})
}

func matchesDesktopAssetArch(name, arch, defaultArch string) bool {
	if arch == "" {
		return true
	}
	for _, token := range strings.FieldsFunc(strings.ReplaceAll(strings.ToLower(name), "x86_64", "amd64"), func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	}) {
		switch token {
		case "x64", "amd64":
			return arch == "amd64"
		case "aarch64", "arm64":
			return arch == "arm64"
		case "x86", "i386", "i686":
			return arch == "386"
		case "arm", "armhf", "riscv64":
			return arch == token || (token == "armhf" && arch == "arm")
		case "universal":
			return arch == "amd64" || arch == "arm64"
		}
	}
	return arch == defaultArch
}

func hasSortedAssets(release catalogRelease) bool {
	for _, asset := range release.Assets {
		before, _, ok := strings.Cut(asset.Name, "-")
		if !ok {
			continue
		}
		switch before {
		case "01", "02", "03", "04", "10", "90", "91":
			return true
		}
	}
	return false
}

// A device that missed the compatibility release must install it before a
// remote task can point it to files only understood by the new updater.
func catalogForDevice(catalog releaseCatalog, policy store.DeviceUpdatePolicy) releaseCatalog {
	legacy := releaseCatalog{Schema: catalog.Schema}
	for _, release := range catalog.Releases {
		if !hasSortedAssets(release) {
			legacy.Releases = append(legacy.Releases, release)
		}
	}
	bridge, ok := resolveUpdateTarget(legacy, policy.Effective, "android", "")
	installed := "v" + policy.Version
	if !ok || !semver.IsValid(installed) || semver.Compare(installed, "v"+bridge.Version) < 0 {
		return legacy
	}
	return catalog
}

func resolveUpdateTarget(catalog releaseCatalog, channel, platform, installer string) (store.UpdateTask, bool) {
	target := store.UpdateTask{Channel: channel}
	if catalog.Schema != 1 {
		return target, false
	}
	var release catalogRelease
	duplicate := false
	for _, candidate := range catalog.Releases {
		if candidate.Draft || !store.ValidUpdateTag(candidate.Tag) ||
			(channel != "preview" && (candidate.Preview || semver.Prerelease(candidate.Tag) != "")) {
			continue
		}
		if candidate.Tag == release.Tag {
			duplicate = true
		} else if release.Tag == "" || semver.Compare(candidate.Tag, release.Tag) > 0 {
			release = candidate
			duplicate = false
		}
	}
	if duplicate || release.Tag == "" {
		return target, false
	}
	target.Version = strings.TrimPrefix(release.Tag, "v")
	var suffixes []string
	platform, arch, _ := strings.Cut(strings.ToLower(strings.TrimSpace(platform)), " ")
	defaultArch := "amd64"
	switch platform {
	case "windows":
		suffixes = []string{"-setup.exe", ".msi"}
	case "darwin", "macos":
		defaultArch = "arm64"
		suffixes = []string{".dmg"}
	case "linux":
		switch installer {
		case ".AppImage", ".deb", ".rpm":
			suffixes = []string{strings.ToLower(installer)}
		}
	case "android":
		return resolveAndroidTarget(release, target)
	}
	if arch == "" {
		arch = defaultArch
	}
	for _, suffix := range suffixes {
		for _, asset := range release.Assets {
			digest, hasSHA := strings.CutPrefix(asset.Digest, "sha256:")
			decoded, err := hex.DecodeString(digest)
			fullURL := releaseDownloadBase + release.Tag + "/" + url.PathEscape(asset.Name)
			if asset.State != "uploaded" || !strings.HasSuffix(strings.ToLower(asset.Name), suffix) ||
				!matchesDesktopAssetArch(asset.Name, arch, defaultArch) ||
				strings.ContainsAny(asset.Name, "/\\") || asset.URL != fullURL || !hasSHA || err != nil || len(decoded) != 32 {
				continue
			}
			target.AssetName, target.AssetURL, target.SHA256 = asset.Name, asset.URL, strings.ToLower(digest)
			return target, true
		}
	}
	return target, false
}

func (s *Server) handleCreateUpdateTask(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	platform, policy, err := s.store.UpdateTarget(claims.UserID, claims.SessionID, deviceID)
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	catalog, err := s.releases.get(r.Context(), policy.Effective, loadReleaseCatalog)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "update_catalog_unavailable")
		return
	}
	target, available := resolveUpdateTarget(catalogForDevice(catalog, policy), policy.Effective, platform, policy.Installer)
	if !available {
		writeErr(w, http.StatusConflict, "update_asset_unavailable")
		return
	}
	target.DeviceID, target.PolicyRevision = deviceID, policy.Revision
	task, err := s.store.CreateUpdateTask(target, store.AuditLog{
		UserID: claims.UserID, SourceDevice: s.sessionDeviceName(claims.SessionID), RemoteIP: clientIP(r),
	})
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	s.hub.BroadcastUpdatePolicies(claims.UserID)
	writeJSON(w, http.StatusCreated, task)
}

func (s *Server) handleCancelUpdateTask(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	device, err := s.store.GetDevice(claims.UserID, r.PathValue("id"))
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	if err := s.store.CancelUpdateTask(store.AuditLog{UserID: claims.UserID, DeviceID: device.ID, DeviceName: device.Name,
		SourceDevice: s.sessionDeviceName(claims.SessionID), RemoteIP: clientIP(r)}, r.PathValue("task"), r.URL.Query().Get("end_waiting") == "1"); err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	s.hub.BroadcastUpdatePolicies(claims.UserID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetUpdateTask(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var task *store.UpdateTask
	var err error
	if id := r.PathValue("id"); id != "" {
		task, err = s.store.LatestUpdateTask(claims.UserID, id)
	} else {
		task, err = s.store.LocalUpdateTask(claims.UserID, claims.SessionID)
	}
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleReportUpdateTask(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var report store.TaskReport
	if err := decodeJSON(w, r, &report); err != nil || len(report.Error) > 512 || len(report.Version) > 128 || report.BuildCode < 0 {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	changed, err := s.store.ReportUpdateTask(claims.SessionID, r.PathValue("id"), report,
		store.AuditLog{UserID: claims.UserID, SourceDevice: s.sessionDeviceName(claims.SessionID), RemoteIP: clientIP(r)})
	if changed {
		s.hub.BroadcastUpdatePolicies(claims.UserID)
	}
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
