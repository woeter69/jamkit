package auth

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestReadEd25519PublicKey(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "public.pem")
	encoded := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := ReadPublicKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(public, loaded) {
		t.Fatal("wrong public key")
	}
	if err := os.WriteFile(path, append(encoded, encoded...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPublicKey(path); err == nil {
		t.Fatal("accepted multiple PEM blocks")
	}
}

func TestReadEd25519PrivateKey(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "private.pem")
	encoded := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := ReadPrivateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(private, loaded) {
		t.Fatal("wrong private key")
	}
	if err := os.WriteFile(path, append(encoded, encoded...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPrivateKey(path); err == nil {
		t.Fatal("accepted multiple private keys")
	}
}
