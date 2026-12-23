package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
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
