package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	renewBefore  = 30 * 24 * time.Hour
	lanDiscovery = "LAN"
)

var webLoopbacks = []string{"localhost", "127.0.0.1", "::1"}

func readWebLeaf(path string) (*x509.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Use the same first certificate block as tls.LoadX509KeyPair.
	for {
		block, rest := pem.Decode(data)
		if block == nil {
			return nil, fmt.Errorf("invalid certificate in %s", path)
		}
		if block.Type == "CERTIFICATE" {
			return x509.ParseCertificate(block.Bytes)
		}
		data = rest
	}
}

// Never issue certificates based on untrusted Host, forwarded headers or SNI.
// A fixed external address also keeps container names and private interfaces
// out of the certificate when deploying behind a port mapping.
func webCertificateHosts() (hosts []string, lan bool) {
	hosts = slices.Clone(webLoopbacks)
	add := func(host string) {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if ip := net.ParseIP(host); ip != nil {
			host = ip.String()
		}
		if host != "" && !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	bind, _, _ := net.SplitHostPort(envOr("XDESK_ADDR", ":8080"))
	bind, _, _ = strings.Cut(bind, "%")
	wildcard := bind == "" || net.ParseIP(bind).IsUnspecified()
	if !wildcard {
		add(bind)
	}
	if external := sanitizePublicHost(envOr("XDESK_PUBLIC_HOST", "")); external != "" {
		add(external)
	} else {
		// A local display name can contain Unicode. Only ASCII names are
		// encodable in a DNS SAN; still serve the loopbacks and LAN IPs.
		if name, err := os.Hostname(); err == nil && !strings.ContainsFunc(name, func(r rune) bool {
			return r <= ' ' || r >= 127 || r == '*' || r == '/' || r == '\\'
		}) {
			add(name)
		}
		if wildcard {
			lan = true
			addrs, _ := net.InterfaceAddrs()
			for _, addr := range addrs {
				if ip, ok := addr.(*net.IPNet); ok && ip.IP.IsPrivate() {
					add(ip.IP.String())
				}
			}
		}
	}
	return hosts, lan
}

func matchesWebHosts(leaf *x509.Certificate, hosts []string, lan bool) bool {
	// A container can receive a new name and private IP on each deployment.
	// Keep the original discovery snapshot until renewal for the same LAN scope.
	if lan && slices.Contains(leaf.Subject.OrganizationalUnit, lanDiscovery) {
		hosts = webLoopbacks
	} else if len(hosts) != len(leaf.DNSNames)+len(leaf.IPAddresses) {
		return false
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			if !slices.ContainsFunc(leaf.IPAddresses, ip.Equal) {
				return false
			}
		} else if !slices.Contains(leaf.DNSNames, host) {
			return false
		}
	}
	return true
}

// Keep a unique key per data volume. Never replace a damaged or missing key
// while a certificate still exists, even during an automatic renewal.
func (w *webTLS) selfSignedKey() (*ecdsa.PrivateKey, error) {
	if w.keyFile == "" {
		if old := w.current.Load(); old != nil {
			return old.PrivateKey.(*ecdsa.PrivateKey), nil
		}
		return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	info, err := os.Lstat(w.keyFile)
	if err == nil {
		if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			return nil, fmt.Errorf("%s must be a private regular file (mode 0600)", w.keyFile)
		}
		data, err := os.ReadFile(w.keyFile)
		if err != nil {
			return nil, err
		}
		block, _ := pem.Decode(data)
		if block == nil || block.Type != "EC PRIVATE KEY" {
			return nil, fmt.Errorf("invalid automatic TLS key in %s", w.keyFile)
		}
		return x509.ParseECPrivateKey(block.Bytes)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if _, err := os.Lstat(w.certFile); !errors.Is(err, os.ErrNotExist) || w.current.Load() != nil {
		return nil, fmt.Errorf("missing automatic TLS key, restore %s", w.keyFile)
	}
	if err := os.MkdirAll(filepath.Dir(w.keyFile), 0700); err != nil {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(w.keyFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if err := saveWebPEM(f, "EC PRIVATE KEY", der); err != nil {
		_ = os.Remove(w.keyFile)
		return nil, err
	}
	return key, nil
}

func saveWebPEM(f *os.File, kind string, der []byte) error {
	err := pem.Encode(f, &pem.Block{Type: kind, Bytes: der})
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func writeWebLeaf(path string, der []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".cert-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := saveWebPEM(f, "CERTIFICATE", der); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (w *webTLS) reloadSelfSigned(now time.Time) error {
	key, err := w.selfSignedKey()
	if err != nil {
		return err
	}
	var leaf *x509.Certificate
	if old := w.current.Load(); old != nil {
		if !key.Equal(old.PrivateKey) {
			return fmt.Errorf("automatic TLS key changed, restore %s", w.keyFile)
		}
		leaf = old.Leaf
	}
	if w.certFile != "" {
		if info, err := os.Lstat(w.certFile); err == nil && !info.Mode().IsRegular() {
			return fmt.Errorf("%s must be a regular certificate file", w.certFile)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		leaf, err = readWebLeaf(w.certFile)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if leaf != nil && (!key.PublicKey.Equal(leaf.PublicKey) || leaf.IsCA ||
			leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) != nil) {
			return fmt.Errorf("automatic certificate %s does not match its signing key", w.certFile)
		}
	}
	hosts, lan := webCertificateHosts()
	if leaf == nil || now.Before(leaf.NotBefore) || !now.Add(renewBefore).Before(leaf.NotAfter) ||
		!matchesWebHosts(leaf, hosts, lan) {
		// A self-signed server leaf has no authority to issue other certificates.
		tmpl := &x509.Certificate{
			Subject:               pkix.Name{CommonName: "XDesk"},
			NotBefore:             now.Add(-5 * time.Minute),
			NotAfter:              now.Add(365 * 24 * time.Hour),
			BasicConstraintsValid: true,
			KeyUsage:              x509.KeyUsageDigitalSignature,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		if lan {
			tmpl.Subject.OrganizationalUnit = []string{lanDiscovery}
		}
		for _, host := range hosts {
			if ip := net.ParseIP(host); ip != nil {
				tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
			} else {
				tmpl.DNSNames = append(tmpl.DNSNames, host)
			}
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			return err
		}
		leaf, err = x509.ParseCertificate(der)
		if err != nil {
			return err
		}
		if w.certFile != "" {
			if err := writeWebLeaf(w.certFile, der); err != nil {
				return err
			}
		}
	}
	w.current.Store(&tls.Certificate{Certificate: [][]byte{leaf.Raw}, Leaf: leaf, PrivateKey: key})
	return nil
}
