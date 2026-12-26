package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func autoWebEnv(t *testing.T) {
	t.Helper()
	t.Setenv("XDESK_ADDR", ":8080")
	t.Setenv("XDESK_PUBLIC_HOST", "")
	t.Setenv("XDESK_DB_PATH", filepath.Join(t.TempDir(), "data", "xdesk.db"))
	t.Setenv("XDESK_TLS_CERT", "")
	t.Setenv("XDESK_TLS_KEY", "")
	t.Setenv("XDESK_HTTPS_ONLY", "")
}

func mustLoadWebTLS(t *testing.T) *webTLS {
	t.Helper()
	w, err := loadWebTLS()
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestWebSelfSignedLifecycle(t *testing.T) {
	autoWebEnv(t)
	if err := checkWebHealth("127.0.0.1:8080"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("probe before startup: %v", err)
	}
	if _, err := os.Stat(webDBPath() + ".tls"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("probe created a TLS directory")
	}
	w := mustLoadWebTLS(t)
	original := w.current.Load().Leaf
	if original.IsCA || original.KeyUsage != x509.KeyUsageDigitalSignature {
		t.Fatal("automatic certificate must only identify this server")
	}
	roots := x509.NewCertPool()
	roots.AddCert(original)
	for _, name := range []string{"localhost", "127.0.0.1", "::1"} {
		if _, err := original.Verify(x509.VerifyOptions{DNSName: name, Roots: roots}); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{filepath.Dir(w.keyFile), w.keyFile} {
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0077 != 0 {
				t.Fatalf("unsafe permissions for %s: %v %v", path, fi, err)
			}
		}
	}
	if second := mustLoadWebTLS(t).current.Load().Leaf; !second.Equal(original) {
		t.Fatal("changed certificate on restart")
	}
	if err := w.reloadSelfSigned(original.NotAfter.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	next := w.current.Load().Leaf
	if !next.NotAfter.After(original.NotAfter) || !bytes.Equal(next.RawSubjectPublicKeyInfo, original.RawSubjectPublicKeyInfo) {
		t.Fatal("renewal failed to retain the same key")
	}
	if onDisk, err := readWebLeaf(w.certFile); err != nil || !onDisk.Equal(next) {
		t.Fatal("renewal did not persist", err)
	}
	t.Setenv("XDESK_DB_PATH", filepath.Join(t.TempDir(), "another.db"))
	if other := mustLoadWebTLS(t).current.Load().Leaf; bytes.Equal(original.RawSubjectPublicKeyInfo, other.RawSubjectPublicKeyInfo) {
		t.Fatal("different deployments share a key")
	}
}

func TestWebSelfSignedHTTPSOnly(t *testing.T) {
	autoWebEnv(t)
	t.Setenv("XDESK_HTTPS_ONLY", "true")
	w := mustLoadWebTLS(t)
	addr := testWebListener(t, w, newTestServer(t))
	if err := checkWebHealth(addr); err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool()},
	}}
	defer c.CloseIdleConnections()
	if r, err := c.Get("http://" + addr + "/api/health"); err == nil {
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Fatal("plaintext accepted")
		}
	}
	if r, err := c.Get("https://" + addr + "/api/health"); err == nil {
		r.Body.Close()
		t.Fatal("untrusted server accepted")
	} else {
		var unknown x509.UnknownAuthorityError
		if !errors.As(err, &unknown) {
			t.Fatal(err)
		}
	}
}

func TestWebSelfSignedNames(t *testing.T) {
	autoWebEnv(t)
	t.Setenv("XDESK_ADDR", "[fd00::15]:8080")
	t.Setenv("XDESK_PUBLIC_HOST", "https://desk.example.test:8080/")
	leaf := mustLoadWebTLS(t).current.Load().Leaf
	for _, name := range []string{"fd00::15", "desk.example.test", "localhost"} {
		if err := leaf.VerifyHostname(name); err != nil {
			t.Fatal(err)
		}
	}
	if len(leaf.DNSNames) != 2 || len(leaf.IPAddresses) != 3 {
		t.Fatal("leaked private interfaces", leaf.DNSNames, leaf.IPAddresses)
	}
	t.Setenv("XDESK_PUBLIC_HOST", "192.168.12.34")
	next := mustLoadWebTLS(t).current.Load().Leaf
	if err := next.VerifyHostname("192.168.12.34"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(next.RawSubjectPublicKeyInfo, leaf.RawSubjectPublicKeyInfo) || next.VerifyHostname("desk.example.test") == nil {
		t.Fatal("external host change failed")
	}
}

func TestWebSelfSignedAddressChanges(t *testing.T) {
	autoWebEnv(t)
	t.Setenv("XDESK_ADDR", "192.0.2.1:8080")
	t.Setenv("XDESK_PUBLIC_HOST", "desk.example.test")
	original := mustLoadWebTLS(t).current.Load().Leaf
	t.Setenv("XDESK_PUBLIC_HOST", "https://DESK.example.test.:8443/")
	if next := mustLoadWebTLS(t).current.Load().Leaf; !next.Equal(original) {
		t.Fatal("the same host on a different port changed the fingerprint")
	}
	for _, tc := range []struct{ addr, public, removed string }{
		{"192.0.2.1:8080", "192.0.2.1", "desk.example.test"},
		{":8080", "localhost", "192.0.2.1"},
		{":8080", "private.example.test", ""},
		{":8080", "", "private.example.test"},
	} {
		t.Setenv("XDESK_ADDR", tc.addr)
		t.Setenv("XDESK_PUBLIC_HOST", tc.public)
		leaf := mustLoadWebTLS(t).current.Load().Leaf
		if tc.removed != "" && leaf.VerifyHostname(tc.removed) == nil {
			t.Errorf("still advertising removed host %q", tc.removed)
		}
		if tc.public != "" && leaf.VerifyHostname(tc.public) != nil {
			t.Errorf("missing host %q", tc.public)
		}
		if !bytes.Equal(leaf.RawSubjectPublicKeyInfo, original.RawSubjectPublicKeyInfo) {
			t.Fatal("address change replaced the key")
		}
	}
}

func TestWebSelfSignedLANDiscovery(t *testing.T) {
	autoWebEnv(t)
	original := mustLoadWebTLS(t).current.Load().Leaf
	// A recreated container can have an entirely new set of discovered names.
	current := []string{"localhost", "127.0.0.1", "::1", "container-2.example.test", "192.0.2.3"}
	if !matchesWebHosts(original, current, true) {
		t.Fatal("a new container identity invalidated the discovery snapshot")
	}
	if matchesWebHosts(original, current, false) {
		t.Fatal("an explicit address change reused the discovery snapshot")
	}
}

func TestWebSelfSignedStorageFailure(t *testing.T) {
	autoWebEnv(t)
	w := mustLoadWebTLS(t)
	old := w.current.Load()
	if runtime.GOOS != "windows" {
		if err := os.Remove(w.certFile); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("missing.pem", w.certFile); err != nil {
			t.Fatal(err)
		}
		if err := w.reload(); err == nil || w.current.Load() != old {
			t.Fatal("accepted a broken certificate link")
		}
		if _, err := os.Readlink(w.certFile); err != nil {
			t.Fatal("overwrote the link", err)
		}
	}
	dir := filepath.Dir(w.keyFile)
	if err := os.Rename(dir, dir+".saved"); err != nil {
		t.Fatal(err)
	}
	mustLoadWebTLS(t)
	if err := w.reload(); err == nil || w.current.Load() != old {
		t.Fatal("a different data volume replaced the running identity")
	}
}

func TestWebSelfSignedKeyLoss(t *testing.T) {
	autoWebEnv(t)
	w := mustLoadWebTLS(t)
	old := w.current.Load()
	if err := os.Remove(w.keyFile); err != nil {
		t.Fatal(err)
	}
	if err := w.reload(); err == nil || old != w.current.Load() {
		t.Fatal("replaced in-memory identity on failure")
	}
	if _, err := loadWebTLS(); err == nil {
		t.Fatal("missing key silently regenerated")
	}
	if err := os.WriteFile(w.keyFile, []byte("bad key"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadWebTLS(); err == nil {
		t.Fatal("corrupt key silently regenerated")
	}
	cert, key, leaf := localTLSFiles(t)
	t.Setenv("XDESK_TLS_CERT", cert)
	t.Setenv("XDESK_TLS_KEY", key)
	if manual := mustLoadWebTLS(t); manual.automatic || !manual.current.Load().Leaf.Equal(leaf) {
		t.Fatal("external pair did not take precedence")
	}
}

func TestWebSelfSignedInMemory(t *testing.T) {
	autoWebEnv(t)
	t.Setenv("XDESK_DB_PATH", ":memory:")
	w := mustLoadWebTLS(t)
	if w.keyFile != "" || w.certFile != "" || w.current.Load().Leaf == nil {
		t.Fatal("in-memory deployment persisted files")
	}
	first := w.current.Load().Leaf
	if err := w.reload(); err != nil || !first.Equal(w.current.Load().Leaf) {
		t.Fatal("changed valid in-memory certificate", err)
	}
	addr := testWebListener(t, w, newTestServer(t))
	if err := checkWebHealth(addr); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDESK_HTTPS_ONLY", "true")
	if err := checkWebHealth(addr); err == nil {
		t.Fatal("HTTPS-only probe accepted HTTP without a trusted certificate")
	}
}
