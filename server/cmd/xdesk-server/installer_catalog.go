package main

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// An anonymous install page may only check this server's build. Coalesce
// simultaneous checks, including failures, without holding a lock during I/O.
type officialInstallers struct {
	mu      sync.Mutex
	current *installerCheck
}
type installerCheck struct {
	ready   chan struct{}
	expires time.Time
	files   []desktopInstaller
	err     error
}

func (s *Server) checkedOfficialInstallers(ctx context.Context) ([]desktopInstaller, error) {
	cache := s.installers.official
	cache.mu.Lock()
	c := cache.current
	if c == nil || (!c.expires.IsZero() && time.Now().After(c.expires)) {
		c = &installerCheck{ready: make(chan struct{})}
		cache.current = c
		go func() {
			probe, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			files, err := s.probeInstallers(probe)
			cache.mu.Lock()
			c.files, c.err = files, err
			c.expires = time.Now().Add(30 * time.Second)
			close(c.ready)
			cache.mu.Unlock()
		}()
	}
	cache.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ready:
		return c.files, c.err
	}
}

func (s *Server) probeInstallers(ctx context.Context) ([]desktopInstaller, error) {
	tag := "v" + s.installers.version
	if semver.Canonical(tag) != tag {
		return nil, errors.New("invalid build version")
	}
	channel := "stable"
	if semver.Prerelease(tag) != "" {
		channel = "preview"
	}
	catalog, err := s.releases.get(ctx, channel, loadReleaseCatalog)
	if err != nil {
		return nil, err
	}
	var match *catalogRelease
	for i := range catalog.Releases {
		rel := &catalog.Releases[i]
		if rel.Draft || rel.Tag != tag || rel.Preview != (channel == "preview") {
			continue
		}
		if match != nil {
			return nil, errors.New("duplicate release")
		}
		match = rel
	}
	if match == nil {
		return nil, nil
	}
	return checkReleaseFiles(ctx, *match, probeDesktopPackage)
}

func checkReleaseFiles(ctx context.Context, rel catalogRelease, probe func(context.Context, catalogAsset) bool) ([]desktopInstaller, error) {
	var files []desktopInstaller
	var assets []catalogAsset
	seen := map[string]bool{}
	for _, asset := range rel.Assets {
		digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
		platform := installerOS(asset.Name, strings.TrimPrefix(rel.Tag, "v"))
		if platform == "" || asset.State != "uploaded" || asset.Size <= 0 || asset.URL != releaseDownloadBase+rel.Tag+"/"+asset.Name || !ok || len(digest) != 64 {
			continue
		}
		if _, err := hex.DecodeString(digest); err != nil {
			continue
		}
		if seen[asset.Name] || len(files) >= 24 {
			return nil, errors.New("invalid desktop release inventory")
		}
		seen[asset.Name] = true
		files = append(files, desktopInstaller{Name: asset.Name, OS: platform, Size: asset.Size, SHA256: strings.ToLower(digest)})
		assets = append(assets, asset)
	}
	ready := make([]bool, len(files))
	var wg sync.WaitGroup
	for i := range assets {
		wg.Go(func() { ready[i] = probe(ctx, assets[i]) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var available []desktopInstaller
	for i, ok := range ready {
		if ok {
			available = append(available, files[i])
		}
	}
	if len(files) > 0 && len(available) == 0 {
		return nil, errors.New("desktop downloads unavailable")
	}
	return available, nil
}

func allowAssetRedirect(req *http.Request, via []*http.Request) error {
	if len(via) <= 3 && req.URL.Scheme == "https" && req.URL.User == nil && req.URL.Port() == "" {
		switch req.URL.Hostname() {
		case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		}
	}
	return http.ErrUseLastResponse
}

func probeDesktopPackage(ctx context.Context, asset catalogAsset) bool {
	client := http.Client{CheckRedirect: allowAssetRedirect}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, asset.URL, nil)
	if err != nil {
		return false
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK && res.ContentLength == asset.Size
}
