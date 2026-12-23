package server

import (
	"bytes"
	"crypto/tls"
	"os"
	"sync"
	"time"

	"github.com/IMQS/log"
	serviceconfig "github.com/IMQS/serviceconfigsgo"
)

// certReloadInterval is how often the SSL certificate files are checked for
// changes.
const certReloadInterval = time.Minute

// certReloader holds the currently active TLS certificate and hot reloads it
// when the certificate or key files change on disk. In container mode the files
// are first re-fetched from the config service.
type certReloader struct {
	certPath string
	keyPath  string
	log      *log.Logger

	mu       sync.RWMutex
	cert     *tls.Certificate
	certData []byte // Contents of the cert file that cert was loaded from
	keyData  []byte // Contents of the key file that cert was loaded from
}

// newCertReloader fetches (in container mode) and loads the certificate. It
// fails if the initial load fails.
func newCertReloader(certPath, keyPath string, logger *log.Logger) (*certReloader, error) {
	r := &certReloader{
		certPath: certPath,
		keyPath:  keyPath,
		log:      logger,
	}
	if serviceconfig.IsContainer() && !Conf.HTTP.CertFromDisk {
		if err := fetchCerts(certPath, keyPath); err != nil {
			return nil, err
		}
	}
	if _, err := r.reloadIfChanged(); err != nil {
		return nil, err
	}
	return r, nil
}

// GetCertificate is used as tls.Config.GetCertificate, so that every new TLS handshake uses the latest certificate.
func (r *certReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cert, nil
}

// reloadIfChanged reads the cert and key files and, if either differs from what is currently loaded,
// parses them and swaps in the new certificate. If parsing fails the current certificate is kept.
func (r *certReloader) reloadIfChanged() (bool, error) {
	certData, err := os.ReadFile(r.certPath)
	if err != nil {
		return false, err
	}
	keyData, err := os.ReadFile(r.keyPath)
	if err != nil {
		return false, err
	}

	r.mu.RLock()
	unchanged := r.cert != nil && bytes.Equal(certData, r.certData) && bytes.Equal(keyData, r.keyData)
	r.mu.RUnlock()
	if unchanged {
		return false, nil
	}

	cert, err := tls.X509KeyPair(certData, keyData)
	if err != nil {
		return false, err
	}

	r.mu.Lock()
	r.cert = &cert
	r.certData = certData
	r.keyData = keyData
	r.mu.Unlock()
	return true, nil
}

// watch checks for certificate changes every certReloadInterval until stop is closed.
func (r *certReloader) watch(stop <-chan struct{}) {
	ticker := time.NewTicker(certReloadInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if serviceconfig.IsContainer() && !Conf.HTTP.CertFromDisk {
				if err := fetchCerts(r.certPath, r.keyPath); err != nil {
					r.log.Errorf("Failed to fetch SSL certificates from config service: %v", err)
					continue
				}
			}
			reloaded, err := r.reloadIfChanged()
			if err != nil {
				r.log.Errorf("Failed to reload SSL certificates, keeping current certificate: %v", err)
			} else if reloaded {
				r.log.Info("SSL certificates changed, reloaded")
			}
		}
	}
}
