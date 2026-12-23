package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IMQS/log"
)

func writeTestCert(t *testing.T, certPath, keyPath, commonName string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDer, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDer}), 0600); err != nil {
		t.Fatal(err)
	}
}

func servedCommonName(t *testing.T, r *certReloader) string {
	t.Helper()
	c, err := r.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf.Subject.CommonName
}

func TestCertReloader(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "fullchain.pem")
	keyPath := filepath.Join(dir, "privkey.pem")
	writeTestCert(t, certPath, keyPath, "first")

	r := &certReloader{certPath: certPath, keyPath: keyPath, log: log.New(log.Stdout, false)}
	if reloaded, err := r.reloadIfChanged(); err != nil || !reloaded {
		t.Fatalf("initial load: reloaded=%v err=%v", reloaded, err)
	}
	if cn := servedCommonName(t, r); cn != "first" {
		t.Fatalf("expected first, got %v", cn)
	}

	// Unchanged files must not trigger a reload
	if reloaded, err := r.reloadIfChanged(); err != nil || reloaded {
		t.Fatalf("unchanged: reloaded=%v err=%v", reloaded, err)
	}

	// Changed files must be picked up
	writeTestCert(t, certPath, keyPath, "second")
	if reloaded, err := r.reloadIfChanged(); err != nil || !reloaded {
		t.Fatalf("changed: reloaded=%v err=%v", reloaded, err)
	}
	if cn := servedCommonName(t, r); cn != "second" {
		t.Fatalf("expected second, got %v", cn)
	}

	// A broken pair (e.g. cert updated but key not yet) must keep the current certificate
	if err := os.WriteFile(keyPath, []byte("garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.reloadIfChanged(); err == nil {
		t.Fatal("expected error for invalid key")
	}
	if cn := servedCommonName(t, r); cn != "second" {
		t.Fatalf("expected second to be kept, got %v", cn)
	}
}

// stubCertSource replaces the container check and config service fetch for the
// duration of the test. The returned counter records how many times a fetch was
// attempted. When fetchCommonName is set, a fetch writes a new certificate with
// that common name, simulating the config service.
func stubCertSource(t *testing.T, container, certFromDisk bool, fetchCommonName string, fetchErr error) *int {
	t.Helper()
	origIsContainer, origFetch, origConf := isContainer, fetchCertsFromConfig, Conf
	t.Cleanup(func() {
		isContainer, fetchCertsFromConfig, Conf = origIsContainer, origFetch, origConf
	})

	Conf = &Config{}
	Conf.HTTP.CertFromDisk = certFromDisk
	isContainer = func() bool { return container }

	fetches := 0
	fetchCertsFromConfig = func(certPath, keyPath string) error {
		fetches++
		if fetchErr != nil {
			return fetchErr
		}
		if fetchCommonName != "" {
			writeTestCert(t, certPath, keyPath, fetchCommonName)
		}
		return nil
	}
	return &fetches
}

func TestCertReloaderFetch(t *testing.T) {
	cases := []struct {
		name         string
		container    bool
		certFromDisk bool
		wantFetch    bool
	}{
		{"not container", false, false, false},
		{"not container, cert from disk", false, true, false},
		{"container", true, false, true},
		{"container, cert from disk", true, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			certPath := filepath.Join(dir, "fullchain.pem")
			keyPath := filepath.Join(dir, "privkey.pem")
			writeTestCert(t, certPath, keyPath, "disk")
			fetches := stubCertSource(t, c.container, c.certFromDisk, "config", nil)

			if got := shouldFetch(); got != c.wantFetch {
				t.Fatalf("shouldFetch: expected %v, got %v", c.wantFetch, got)
			}

			r, err := newCertReloader(certPath, keyPath, log.New(log.Stdout, false))
			if err != nil {
				t.Fatal(err)
			}
			wantFetches, wantCN := 0, "disk"
			if c.wantFetch {
				wantFetches, wantCN = 1, "config"
			}
			if *fetches != wantFetches {
				t.Fatalf("expected %v fetches, got %v", wantFetches, *fetches)
			}
			if cn := servedCommonName(t, r); cn != wantCN {
				t.Fatalf("expected %v, got %v", wantCN, cn)
			}

			// A subsequent refresh (as done by watch) must honour the same
			// check
			if err := r.fetchIfNeeded(); err != nil {
				t.Fatal(err)
			}
			if c.wantFetch {
				wantFetches++
			}
			if *fetches != wantFetches {
				t.Fatalf("expected %v fetches after refresh, got %v", wantFetches, *fetches)
			}
		})
	}
}

func TestCertReloaderFetchError(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "fullchain.pem")
	keyPath := filepath.Join(dir, "privkey.pem")
	writeTestCert(t, certPath, keyPath, "disk")
	fetchErr := errors.New("config service unavailable")

	// Fetch failure must fail start up when the certificates come from the
	// config service
	stubCertSource(t, true, false, "", fetchErr)
	if _, err := newCertReloader(certPath, keyPath, log.New(log.Stdout, false)); !errors.Is(err, fetchErr) {
		t.Fatalf("expected fetch error, got %v", err)
	}

	// With CertFromDisk the config service is never consulted, so its failure
	// is irrelevant
	stubCertSource(t, true, true, "", fetchErr)
	r, err := newCertReloader(certPath, keyPath, log.New(log.Stdout, false))
	if err != nil {
		t.Fatal(err)
	}
	if cn := servedCommonName(t, r); cn != "disk" {
		t.Fatalf("expected disk, got %v", cn)
	}
}
