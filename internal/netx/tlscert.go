// Package netx provides direct-internet reachability for Vholta P2P mesh links without Tor:
// a persistent self-signed TLS identity (pinned via its SHA-256 fingerprint in invite URLs),
// a TLS/plain protocol-sniffing listener, UPnP IGD port mapping and STUN public-IP discovery.
package netx

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const certFileName = "mesh-tls.pem"

// LoadOrCreateCert returns the node's persistent mesh TLS certificate and its SHA-256 fingerprint (hex).
// The certificate is self-signed; peers authenticate it by pinning the fingerprint carried in
// wss://...?fp=<hex> invite URLs, while message authenticity is still enforced by Ed25519 signatures.
func LoadOrCreateCert(dataDir string) (tls.Certificate, string, error) {
	path := filepath.Join(dataDir, certFileName)
	if raw, err := os.ReadFile(path); err == nil {
		if cert, err := tls.X509KeyPair(raw, raw); err == nil && len(cert.Certificate) > 0 {
			if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err == nil && time.Now().Before(leaf.NotAfter) {
				return cert, Fingerprint(cert.Certificate[0]), nil
			}
		}
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return tls.Certificate{}, "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "vholta-mesh"},
		NotBefore:             time.Now().Add(-24 * time.Hour),
		NotAfter:              time.Now().AddDate(20, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"vholta-mesh"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	pemData := append(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})...,
	)
	_ = os.MkdirAll(dataDir, 0o700)
	if err := os.WriteFile(path, pemData, 0o600); err != nil {
		return tls.Certificate{}, "", err
	}
	cert, err := tls.X509KeyPair(pemData, pemData)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	return cert, Fingerprint(der), nil
}

// Fingerprint returns the lowercase hex SHA-256 of a DER certificate.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// ServerTLSConfig builds the listener-side TLS config.
func ServerTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
}

// ClientTLSConfigFor returns the dialer TLS config for a wss:// mesh URL. When the URL carries a
// ?fp= pin, the peer certificate must match it exactly; otherwise the link is encrypted but unpinned
// (peers are still authenticated at the mesh layer by Ed25519-signed messages).
func ClientTLSConfigFor(rawURL string) *tls.Config {
	pin := ""
	if u, err := url.Parse(rawURL); err == nil {
		pin = strings.ToLower(strings.TrimSpace(u.Query().Get("fp")))
	}
	cfg := &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // self-signed mesh certs are verified via fingerprint pin below
		MinVersion:         tls.VersionTLS12,
		ServerName:         "vholta-mesh",
	}
	if pin != "" {
		cfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("peer presented no certificate")
			}
			got := Fingerprint(rawCerts[0])
			if subtle.ConstantTimeCompare([]byte(got), []byte(pin)) != 1 {
				return errors.New("mesh TLS fingerprint mismatch")
			}
			return nil
		}
	}
	return cfg
}
