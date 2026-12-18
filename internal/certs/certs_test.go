package certs

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/master2sid2/tcm/internal/store"
)

func TestIssueFromGeneratedCA(t *testing.T) {
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st)

	if _, _, err := m.CertFor(t.Context(), []string{"a.lan"}); !errors.Is(err, ErrNoCA) {
		t.Fatalf("expected ErrNoCA, got %v", err)
	}
	if err := m.Generate(t.Context(), "Test CA", 24*time.Hour*365); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := m.CertFor(t.Context(), []string{"b.lan", "A.lan", "10.0.0.1"})
	if err != nil || keyPEM == "" {
		t.Fatal(err)
	}
	block, rest := pem.Decode([]byte(certPEM))
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	caBlock, _ := pem.Decode(rest)
	ca, _ := x509.ParseCertificate(caBlock.Bytes)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "a.lan"}); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if len(leaf.IPAddresses) != 1 {
		t.Fatalf("ip SANs = %v", leaf.IPAddresses)
	}

	// Cached: same certificate for the same host set in another order.
	again, _, _ := m.CertFor(t.Context(), []string{"10.0.0.1", "a.lan", "b.lan"})
	if again != certPEM {
		t.Fatal("expected cached certificate")
	}
	// A fresh manager reloads both the CA and certificates from the database.
	m2 := NewManager(st)
	reloaded, _, _ := m2.CertFor(t.Context(), []string{"a.lan", "b.lan", "10.0.0.1"})
	if reloaded != certPEM {
		t.Fatal("expected certificate from database")
	}
	// Import requires a CA certificate with matching key.
	if err := m.Import(t.Context(), certPEM, keyPEM); err == nil {
		t.Fatal("leaf certificate must be rejected as CA")
	}
}

func TestDeleteCA(t *testing.T) {
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st)
	if err := m.DeleteCA(t.Context()); !errors.Is(err, ErrNoCA) {
		t.Fatalf("delete without CA: %v", err)
	}
	if err := m.Generate(t.Context(), "Test CA", 24*time.Hour*365); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.CertFor(t.Context(), []string{"a.lan"}); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteCA(t.Context()); err != nil {
		t.Fatal(err)
	}
	if info, _ := m.Info(t.Context()); info.Configured {
		t.Fatal("CA still configured")
	}
	if list, _ := m.List(t.Context()); len(list) != 0 {
		t.Fatalf("certificates left: %d", len(list))
	}
	// A fresh manager (restart) must not find the CA either.
	if info, _ := NewManager(st).Info(t.Context()); info.Configured {
		t.Fatal("CA survived a reload")
	}
	if _, _, err := m.CertFor(t.Context(), []string{"a.lan"}); !errors.Is(err, ErrNoCA) {
		t.Fatalf("issue after delete: %v", err)
	}
}
