// Package safety implements the safety-gated features: the MITM/TLS
// interception proxy with traffic capture, the allow-listed service relay,
// the local plugin system, allow-listed shell launch, and local radar
// stats. Every feature is off by default and enabled only from Settings;
// the HTTP layer (internal/httpapi/safety_api.go) owns that gating.
//
// Behavior follows OmniRoute's MITM stack (opt-in, loopback by default,
// a locally generated CA issuing per-host leaf certificates, captured
// exchanges shown in Activity), reimplemented with the Go standard
// library only.
package safety

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// CA is the local interception certificate authority. The key lives in the
// data directory with 0600 permissions and never leaves the machine.
type CA struct {
	cert     *x509.Certificate
	key      *ecdsa.PrivateKey
	certPEM  []byte
	certPath string

	mu     sync.Mutex
	leaves map[string]*tls.Certificate
}

const (
	caCertFile = "mitm-ca.crt"
	caKeyFile  = "mitm-ca.key"
)

// EnsureCA loads the CA from dir, generating and storing one on first use.
func EnsureCA(dir string) (*CA, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	certPath := filepath.Join(dir, caCertFile)
	keyPath := filepath.Join(dir, caKeyFile)
	certPEM, certErr := os.ReadFile(certPath)
	keyPEM, keyErr := os.ReadFile(keyPath)
	if certErr == nil && keyErr == nil {
		if ca, err := parseCA(certPEM, keyPEM, certPath); err == nil {
			return ca, nil
		}
	}
	return generateCA(certPath, keyPath)
}

// RegenerateCA replaces the CA with a fresh one. Clients must install the
// new certificate; the old one should be uninstalled.
func RegenerateCA(dir string) (*CA, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return generateCA(filepath.Join(dir, caCertFile), filepath.Join(dir, caKeyFile))
}

func generateCA(certPath, keyPath string) (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "WowRouter MITM CA",
			Organization: []string{"WowRouter (local traffic capture)"},
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(5, 0, 0),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return nil, err
	}
	return parseCA(certPEM, keyPEM, certPath)
}

func parseCA(certPEM, keyPEM []byte, certPath string) (*CA, error) {
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil {
		return nil, fmt.Errorf("stored MITM CA certificate is not valid PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, err
	}
	if !cert.IsCA {
		return nil, fmt.Errorf("stored MITM certificate is not a CA")
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, fmt.Errorf("stored MITM CA key is not valid PEM")
	}
	key, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, err
	}
	return &CA{cert: cert, key: key, certPEM: certPEM, certPath: certPath, leaves: map[string]*tls.Certificate{}}, nil
}

// PEM returns the CA certificate in PEM form, for installation in clients.
func (c *CA) PEM() string { return string(c.certPEM) }

// CertPath is where the CA certificate file lives on disk.
func (c *CA) CertPath() string { return c.certPath }

// Fingerprint is the SHA-256 fingerprint of the CA certificate.
func (c *CA) Fingerprint() string {
	sum := sha256.Sum256(c.cert.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = strings.ToUpper(hex.EncodeToString([]byte{b}))
	}
	return strings.Join(parts, ":")
}

// Leaf returns a cached per-host certificate signed by the CA.
func (c *CA) Leaf(host string) (*tls.Certificate, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" {
		return nil, fmt.Errorf("empty host for leaf certificate")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if leaf, ok := c.leaves[host]; ok {
		return leaf, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, &key.PublicKey, c.key)
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	leaf := &tls.Certificate{
		Certificate: [][]byte{der, c.cert.Raw},
		PrivateKey:  key,
		Leaf:        parsed,
	}
	// Bound the cache: SNI hostnames are client-controlled, so an
	// unbounded map grows with every distinct name a client asks for.
	if len(c.leaves) >= 512 {
		for cached := range c.leaves {
			delete(c.leaves, cached)
			break
		}
	}
	c.leaves[host] = leaf
	return leaf, nil
}

// InstallInstructions returns per-OS text for trusting and removing the CA.
// WowRouter never installs it itself; the user runs these steps.
func (c *CA) InstallInstructions() map[string]string {
	p := c.certPath
	return map[string]string{
		"linux": "Install: sudo cp " + p + " /usr/local/share/ca-certificates/wowrouter-mitm.crt && sudo update-ca-certificates\n" +
			"Uninstall: sudo rm /usr/local/share/ca-certificates/wowrouter-mitm.crt && sudo update-ca-certificates --fresh\n" +
			"Firefox/Chrome may use their own store: import the file under Settings > Privacy > Certificates.",
		"macos": "Install: sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain " + p + "\n" +
			"Uninstall: sudo security delete-certificate -c \"WowRouter MITM CA\" /Library/Keychains/System.keychain",
		"windows": "Install (admin PowerShell): Import-Certificate -FilePath \"" + p + "\" -CertStoreLocation Cert:\\LocalMachine\\Root\n" +
			"Uninstall (admin PowerShell): Get-ChildItem Cert:\\LocalMachine\\Root | Where-Object Subject -match 'WowRouter MITM CA' | Remove-Item",
		"node": "Per-process (no system change): NODE_EXTRA_CA_CERTS=" + p + " node app.js",
		"curl": "Per-request (no system change): curl --cacert " + p + " https://example.com",
	}
}
