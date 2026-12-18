// Package certs manages the built-in certificate authority and issues leaf certificates
// that are delivered to the LB Traefik inline through the HTTP provider (tls.certificates).
package certs

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/master2sid2/tcm/internal/store"
)

const (
	keyCA         = "ca"
	leafValidity  = 365 * 24 * time.Hour
	renewBefore   = 30 * 24 * time.Hour
	clockSkewSlop = time.Hour
)

// ErrNoCA is returned when a certificate is requested but no CA is configured.
var ErrNoCA = errors.New("no CA configured")

type storedCA struct {
	CertPEM  string `json:"certPem"`
	KeyPEM   string `json:"keyPem"`
	Imported bool   `json:"imported"`
}

// CAInfo describes the configured CA for the UI.
type CAInfo struct {
	Configured  bool      `json:"configured"`
	Imported    bool      `json:"imported"`
	Subject     string    `json:"subject,omitempty"`
	NotBefore   time.Time `json:"notBefore,omitzero"`
	NotAfter    time.Time `json:"notAfter,omitzero"`
	Fingerprint string    `json:"fingerprint,omitempty"` // SHA-256 of the DER certificate
	KeyType     string    `json:"keyType,omitempty"`
}

// Manager owns the CA and the issued certificates.
type Manager struct {
	st *store.Store

	mu     sync.Mutex
	loaded bool
	caCert *x509.Certificate
	caKey  crypto.Signer
	caPEM  string
	info   CAInfo
	cache  map[string]*store.Certificate // by normalized domain key
}

// NewManager creates a manager backed by st.
func NewManager(st *store.Store) *Manager {
	return &Manager{st: st, cache: map[string]*store.Certificate{}}
}

func (m *Manager) load(ctx context.Context) error {
	if m.loaded {
		return nil
	}
	var sc storedCA
	ok, err := m.st.GetKV(ctx, keyCA, &sc)
	if err != nil {
		return err
	}
	if ok {
		cert, key, err := parsePair(sc.CertPEM, sc.KeyPEM)
		if err != nil {
			return fmt.Errorf("stored CA is invalid: %w", err)
		}
		m.setCA(cert, key, sc.CertPEM, sc.Imported)
	}
	certs, err := m.st.ListCertificates(ctx)
	if err != nil {
		return err
	}
	for _, c := range certs {
		m.cache[c.Domains] = c
	}
	m.loaded = true
	return nil
}

func (m *Manager) setCA(cert *x509.Certificate, key crypto.Signer, certPEM string, imported bool) {
	sum := sha256.Sum256(cert.Raw)
	m.caCert, m.caKey, m.caPEM = cert, key, certPEM
	m.info = CAInfo{
		Configured:  true,
		Imported:    imported,
		Subject:     cert.Subject.String(),
		NotBefore:   cert.NotBefore,
		NotAfter:    cert.NotAfter,
		Fingerprint: strings.ToUpper(hex.EncodeToString(sum[:])),
		KeyType:     keyType(key),
	}
}

// Info returns information about the configured CA.
func (m *Manager) Info(ctx context.Context) (CAInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.load(ctx); err != nil {
		return CAInfo{}, err
	}
	return m.info, nil
}

// CAPEM returns the CA certificate in PEM form.
func (m *Manager) CAPEM(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.load(ctx); err != nil {
		return "", err
	}
	if m.caCert == nil {
		return "", ErrNoCA
	}
	return m.caPEM, nil
}

// Generate creates a new self-signed CA (ECDSA P-256) and drops previously issued certificates.
func (m *Manager) Generate(ctx context.Context, commonName string, validity time.Duration) error {
	if commonName == "" {
		commonName = "TCM Private CA"
	}
	if validity <= 0 {
		validity = 10 * 365 * 24 * time.Hour
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := randSerial()
	if err != nil {
		return err
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName, Organization: []string{"TCM"}},
		NotBefore:             time.Now().Add(-clockSkewSlop),
		NotAfter:              time.Now().Add(validity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	return m.replaceCA(ctx, certPEM, keyPEM, false)
}

// Import installs an existing CA certificate and private key (PEM).
func (m *Manager) Import(ctx context.Context, certPEM, keyPEM string) error {
	cert, _, err := parsePair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	if !cert.IsCA {
		return errors.New("certificate is not a CA (basicConstraints CA:TRUE missing)")
	}
	if time.Now().After(cert.NotAfter) {
		return errors.New("CA certificate has expired")
	}
	return m.replaceCA(ctx, certPEM, keyPEM, true)
}

func (m *Manager) replaceCA(ctx context.Context, certPEM, keyPEM string, imported bool) error {
	cert, key, err := parsePair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.st.SetKV(ctx, keyCA, storedCA{CertPEM: certPEM, KeyPEM: keyPEM, Imported: imported}); err != nil {
		return err
	}
	if err := m.st.DeleteAllCertificates(ctx); err != nil {
		return err
	}
	clear(m.cache)
	m.setCA(cert, key, certPEM, imported)
	m.loaded = true
	return nil
}

// DeleteCA removes the CA together with every certificate it issued.
// Callers check first that no route relies on the CA.
func (m *Manager) DeleteCA(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.load(ctx); err != nil {
		return err
	}
	if m.caCert == nil {
		return ErrNoCA
	}
	if err := m.st.DeleteAllCertificates(ctx); err != nil {
		return err
	}
	if err := m.st.DeleteKV(ctx, keyCA); err != nil {
		return err
	}
	clear(m.cache)
	m.caCert, m.caKey, m.caPEM, m.info = nil, nil, "", CAInfo{}
	return nil
}

// List returns all issued certificates.
func (m *Manager) List(ctx context.Context) ([]*store.Certificate, error) {
	return m.st.ListCertificates(ctx)
}

// Delete removes an issued certificate (it will be re-issued on demand).
func (m *Manager) Delete(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.st.DeleteCertificate(ctx, id); err != nil {
		return err
	}
	for k, c := range m.cache {
		if c.ID == id {
			delete(m.cache, k)
		}
	}
	return nil
}

// CertFor returns a certificate chain and key for hosts, issuing or renewing it when needed.
func (m *Manager) CertFor(ctx context.Context, hosts []string) (certPEM, keyPEM string, err error) {
	key := DomainKey(hosts)
	if key == "" {
		return "", "", errors.New("no host names")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.load(ctx); err != nil {
		return "", "", err
	}
	if m.caCert == nil {
		return "", "", ErrNoCA
	}
	if c, ok := m.cache[key]; ok && time.Until(c.NotAfter) > renewBefore {
		return c.CertPEM, c.KeyPEM, nil
	}
	c, err := m.issue(strings.Split(key, ","))
	if err != nil {
		return "", "", err
	}
	c.Domains = key
	if err := m.st.UpsertCertificate(ctx, c); err != nil {
		return "", "", err
	}
	m.cache[key] = c
	return c.CertPEM, c.KeyPEM, nil
}

func (m *Manager) issue(hosts []string) (*store.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := randSerial()
	if err != nil {
		return nil, err
	}
	nb := time.Now().Add(-clockSkewSlop)
	na := nb.Add(leafValidity)
	if na.After(m.caCert.NotAfter) {
		na = m.caCert.NotAfter
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: hosts[0]},
		NotBefore:             nb,
		NotAfter:              na,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, m.caCert, &key.PublicKey, m.caKey)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	chain := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) + m.caPEM
	return &store.Certificate{
		CertPEM:   chain,
		KeyPEM:    string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
		NotBefore: nb,
		NotAfter:  na,
	}, nil
}

// DomainKey normalizes a host list into a stable, comma-separated key.
func DomainKey(hosts []string) string {
	var out []string
	for _, h := range hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			out = append(out, h)
		}
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), ",")
}

func randSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

func parsePair(certPEM, keyPEM string) (*x509.Certificate, crypto.Signer, error) {
	cb, _ := pem.Decode([]byte(certPEM))
	if cb == nil || cb.Type != "CERTIFICATE" {
		return nil, nil, errors.New("certificate: no PEM CERTIFICATE block found")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("certificate: %w", err)
	}
	key, err := parseKey(keyPEM)
	if err != nil {
		return nil, nil, err
	}
	if !publicKeysEqual(cert.PublicKey, key.Public()) {
		return nil, nil, errors.New("private key does not match the certificate")
	}
	return cert, key, nil
}

func parseKey(keyPEM string) (crypto.Signer, error) {
	kb, _ := pem.Decode([]byte(keyPEM))
	if kb == nil {
		return nil, errors.New("private key: no PEM block found")
	}
	if strings.Contains(kb.Type, "ENCRYPTED") {
		return nil, errors.New("private key: encrypted keys are not supported")
	}
	if k, err := x509.ParsePKCS8PrivateKey(kb.Bytes); err == nil {
		if s, ok := k.(crypto.Signer); ok {
			return s, nil
		}
		return nil, errors.New("private key: unsupported type")
	}
	if k, err := x509.ParseECPrivateKey(kb.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(kb.Bytes); err == nil {
		return k, nil
	}
	return nil, errors.New("private key: unsupported format (use PKCS#8, SEC1 or PKCS#1)")
}

func publicKeysEqual(a, b crypto.PublicKey) bool {
	type equaler interface{ Equal(crypto.PublicKey) bool }
	if e, ok := a.(equaler); ok {
		return e.Equal(b)
	}
	return false
}

func keyType(k crypto.Signer) string {
	switch k := k.(type) {
	case *ecdsa.PrivateKey:
		return "ECDSA " + k.Curve.Params().Name
	case *rsa.PrivateKey:
		return fmt.Sprintf("RSA %d", k.N.BitLen())
	case ed25519.PrivateKey:
		return "Ed25519"
	}
	return "unknown"
}
