package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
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
	Tag       string         `json:"tag_name"`
	Preview   bool           `json:"prerelease"`
	BuildCode int            `json:"android_version_code"`
	Assets    []catalogAsset `json:"assets"`
}

type catalogAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	State  string `json:"state"`
	Digest string `json:"digest"`
}

func loadReleaseCatalog(ctx context.Context, channel string) (releaseCatalog, error) {
	var catalog releaseCatalog
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://zero-kit.github.io/XDesk/manifest-"+channel+".json", nil)
	if err != nil {
		return catalog, err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return catalog, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return catalog, errors.New("release catalog unavailable")
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&catalog)
	return catalog, err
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

func resolveUpdateTarget(catalog releaseCatalog, channel, platform, installer string) (store.UpdateTask, bool) {
	target := store.UpdateTask{Channel: channel}
	if catalog.Schema != 1 {
		return target, false
	}
	var release catalogRelease
	for _, candidate := range catalog.Releases {
		if semver.IsValid(candidate.Tag) && (channel == "preview" || !candidate.Preview && semver.Prerelease(candidate.Tag) == "") &&
			(release.Tag == "" || semver.Compare(candidate.Tag, release.Tag) > 0) {
			release = candidate
		}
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
		defaultArch, arch = "", "" // The released Android APK includes both supported ABIs.
		suffixes = []string{".apk"}
		target.BuildCode = release.BuildCode
		if target.BuildCode <= 0 {
			return target, false
		}
	}
	if arch == "" {
		arch = defaultArch
	}
	for _, suffix := range suffixes {
		for _, asset := range release.Assets {
			digest, hasSHA := strings.CutPrefix(asset.Digest, "sha256:")
			decoded, err := hex.DecodeString(digest)
			fullURL := "https://github.com/Zero-kit/XDesk/releases/download/" + release.Tag + "/" + url.PathEscape(asset.Name)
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
	device, err := s.store.GetDevice(claims.UserID, deviceID)
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	policies, err := s.store.GetUpdatePolicies(claims.UserID, claims.SessionID)
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	for _, policy := range policies.Devices {
		if policy.DeviceID != deviceID {
			continue
		}
		catalog, err := loadReleaseCatalog(r.Context(), policy.Effective)
		if err != nil {
			writeErr(w, http.StatusBadGateway, "update_catalog_unavailable")
			return
		}
		target, available := resolveUpdateTarget(catalog, policy.Effective, device.OS, policy.Installer)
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
		return
	}
	writeUpdatePolicyError(w, store.ErrNotFound)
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
