package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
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
	if _, err := tls.LoadX509KeyPair(result.TLSServerCert, result.TLSServerKey); err != nil {
		t.Fatal(err)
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
