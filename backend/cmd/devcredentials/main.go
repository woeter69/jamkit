// devcredentials creates local-only credentials for exercising the headless
// server. It is not an account login or production token issuance service.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"appljamkit/backend/internal/auth"
)

type output struct {
	TLSServerCert string    `json:"tls_server_cert,omitempty"`
	TLSServerKey  string    `json:"tls_server_key,omitempty"`
	JWTPublicKey  string    `json:"jwt_public_key,omitempty"`
	JWTPrivateKey string    `json:"jwt_private_key,omitempty"`
	AccessToken   string    `json:"access_token"`
	ExpiresAt     time.Time `json:"expires_at"`
}

func main() {
	directory := flag.String("out", "", "directory for new local credentials")
	existing := flag.String("signing-key", "", "existing development JWT private key for another user token")
	user := flag.String("user", "", "user ID to place in the local access token")
	tokenOut := flag.String("token-out", "", "write the token to a new private file instead of stdout")
	flag.Parse()
	if *user == "" || (*directory == "") == (*existing == "") {
		fatal(errors.New("specify -user and exactly one of -out or -signing-key"))
	}
	var private ed25519.PrivateKey
	var result output
	if *existing != "" {
		var err error
		private, err = auth.ReadPrivateKey(*existing)
		if err != nil {
			fatal(err)
		}
	} else {
		var err error
		_, private, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fatal(err)
		}
		result, err = createCredentials(*directory, private)
		if err != nil {
			fatal(err)
		}
	}
	now := time.Now()
	issuer, err := auth.NewIssuer(private, "appljamkit", "jamkit-client")
	if err != nil {
		fatal(err)
	}
	result.AccessToken, err = issuer.Issue(*user, now, 5*time.Minute)
	if err != nil {
		fatal(err)
	}
	result.ExpiresAt = now.Add(5 * time.Minute)
	if *tokenOut != "" {
		if err := writeToken(*tokenOut, result.AccessToken); err != nil {
			fatal(err)
		}
		result.AccessToken = ""
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fatal(err)
	}
}

func writeToken(path, token string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.WriteString(token + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func createCredentials(directory string, private ed25519.PrivateKey) (output, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return output{}, err
	}
	publicDER, err := x509.MarshalPKIXPublicKey(private.Public())
	if err != nil {
		return output{}, err
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return output{}, err
	}
	tlsPublic, tlsPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return output{}, err
	}
	tlsPrivateDER, err := x509.MarshalPKCS8PrivateKey(tlsPrivate)
	if err != nil {
		return output{}, err
	}
	now := time.Now()
	certTemplate := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	certDER, err := x509.CreateCertificate(rand.Reader, certTemplate, certTemplate, tlsPublic, tlsPrivate)
	if err != nil {
		return output{}, err
	}
	result := output{JWTPublicKey: filepath.Join(directory, "jwt-public.pem"), JWTPrivateKey: filepath.Join(directory, "jwt-private.pem"), TLSServerCert: filepath.Join(directory, "tls-server.pem"), TLSServerKey: filepath.Join(directory, "tls-server.key")}
	files := []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{result.JWTPublicKey, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}), 0600},
		{result.JWTPrivateKey, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}), 0600},
		{result.TLSServerCert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0600},
		{result.TLSServerKey, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: tlsPrivateDER}), 0600},
	}
	for _, file := range files {
		writer, err := os.OpenFile(file.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, file.mode)
		if err != nil {
			return output{}, err
		}
		if _, err := writer.Write(file.data); err != nil {
			writer.Close()
			return output{}, err
		}
		if err := writer.Close(); err != nil {
			return output{}, err
		}
	}
	return result, nil
}

func fatal(err error) { _, _ = os.Stderr.WriteString(err.Error() + "\n"); os.Exit(1) }
