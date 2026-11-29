package main

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"appljamkit/backend/internal/auth"
)

func TestLocalCredentialsAreUsableAndNeverOverwritten(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	result, err := createCredentials(filepath.Join(t.TempDir(), "credentials"), private)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.ReadPublicKey(result.JWTPublicKey); err != nil {
		t.Fatal(err)
	}
	pair, err := tls.LoadX509KeyPair(result.TLSServerCert, result.TLSServerKey)
	if err != nil {
		t.Fatal(err)
	}
	if key, ok := pair.PrivateKey.(*ecdsa.PrivateKey); !ok || key.Curve.Params().Name != "P-256" {
		t.Fatal("development TLS must use P-256 for native provider compatibility")
	}
	caPEM, err := os.ReadFile(result.TLSCACert)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(caPEM)
	if block == nil {
		t.Fatal("CA missing")
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if !ca.IsCA || ca.KeyUsage&x509.KeyUsageCertSign == 0 || leaf.IsCA {
		t.Fatal("invalid CA/leaf profiles")
	}
	if err := leaf.CheckSignatureFrom(ca); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	for _, host := range []string{"localhost", "127.0.0.1"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: host}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "wrong.invalid"}); err == nil {
		t.Fatal("wrong hostname accepted")
	}
	files, err := os.ReadDir(filepath.Dir(result.TLSCACert))
	if err != nil || len(files) != 5 {
		t.Fatal("unexpected credential files; CA private key must not be persisted")
	}
	for _, path := range []string{result.JWTPrivateKey, result.TLSServerKey} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("permissions for %s: %v", path, info.Mode())
		}
	}
	if _, err := createCredentials(filepath.Dir(result.JWTPrivateKey), private); err == nil {
		t.Fatal("overwrote existing key material")
	}
	empty := t.TempDir()
	if _, err := createCredentials(empty, private); err == nil {
		t.Fatal("existing output directory accepted")
	}
	remaining, err := os.ReadDir(empty)
	if err != nil || len(remaining) != 0 {
		t.Fatal("modified existing directory")
	}
}

func TestTokenFileIsPrivateAndNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alice.token")
	if err := writeToken(path, "sample-token"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("token permissions: %v", info.Mode())
	}
	if err := writeToken(path, "replacement"); err == nil {
		t.Fatal("overwrote access token")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "sample-token\n" {
		t.Fatal("original access token changed")
	}
}
