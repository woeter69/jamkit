// androidfixture is a loopback-only, ephemeral test server for Kotlin/Swift/Go checks.
// Its signing keys and access tokens exist only for the lifetime of this process.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"flag"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func main() {
	directory := flag.String("directory", "", "private test output directory")
	certificateHost := flag.String("certificate-host", "localhost", "certificate DNS name; non-default omits the loopback IP SAN")
	tlsVersion := flag.String("tls-version", "1.3", "fixture-only protocol version: 1.2 or 1.3")
	delay := flag.Duration("identity-delay", 0, "fixture-only identity delay, at most one second")
	identityBytes := flag.Int("identity-bytes", 0, "fixture-only oversized identity response, at most 100 KiB")
	flag.Parse()
	if err := run(*directory, fixtureOptions{*certificateHost, *tlsVersion, *delay, *identityBytes}); err != nil {
		fmt.Fprintln(os.Stderr, "fixture failed:", err)
		os.Exit(1)
	}
}

type fixtureOptions struct {
	certificateHost, tlsVersion string
	identityDelay               time.Duration
	identityBytes               int
}

func (o fixtureOptions) validate() error {
	if (o.tlsVersion != "1.2" && o.tlsVersion != "1.3") || o.certificateHost == "" || len(o.certificateHost) > 253 || o.identityDelay < 0 || o.identityDelay > time.Second || o.identityBytes < 0 || o.identityBytes > 100*1024 {
		return fmt.Errorf("invalid fixture options")
	}
	return nil
}
func run(directory string, options fixtureOptions) error {
	if directory == "" {
		return fmt.Errorf("directory required")
	}
	if err := options.validate(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	tlsPrivate, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	caPrivate, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Jamkit ephemeral fixture CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(5 * time.Minute), KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, IsCA: true, BasicConstraintsValid: true}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caPrivate.PublicKey, caPrivate)
	if err != nil {
		return err
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(5 * time.Minute), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert.DNSNames = []string{options.certificateHost}
	if options.certificateHost != "localhost" {
		cert.IPAddresses = nil
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, ca, &tlsPrivate.PublicKey, caPrivate)
	if err != nil {
		return err
	}
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	issuer, err := auth.NewIssuer(private, "kotlin-fixture", "jamkit-client")
	if err != nil {
		return err
	}
	verifier, err := auth.NewVerifier(public, "kotlin-fixture", "jamkit-client")
	if err != nil {
		return err
	}
	token, err := issuer.Issue("kotlin-host", now, time.Minute)
	if err != nil {
		return err
	}
	guestToken, err := issuer.Issue("kotlin-guest", now, time.Minute)
	if err != nil {
		return err
	}
	service, err := transport.NewAuthenticatedServer(ctx, nil, verifier)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	version := uint16(tls.VersionTLS13)
	if options.tlsVersion == "1.2" {
		version = tls.VersionTLS12
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: version, MaxVersion: version, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: tlsPrivate}}})), grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if info.FullMethod == pb.JamService_GetIdentity_FullMethodName {
			if options.identityDelay > 0 {
				timer := time.NewTimer(options.identityDelay)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if options.identityBytes > 0 {
				return &pb.GetIdentityResponse{ParticipantId: strings.Repeat("x", options.identityBytes)}, nil
			}
		}
		return handler(ctx, req)
	}))
	pb.RegisterJamServiceServer(server, service)
	library, err := transport.NewLibraryServer(service, nil)
	if err != nil {
		return err
	}
	pb.RegisterLibraryServiceServer(server, library)
	defer server.Stop()
	if err := os.WriteFile(filepath.Join(directory, "ca.crt"), certificate, 0600); err != nil {
		return err
	}
	// Publishing readiness last prevents readers from seeing a partial token or certificate.
	properties := fmt.Sprintf("port=%d\ntoken=%s\nguest_token=%s\n", listener.Addr().(*net.TCPAddr).Port, token, guestToken)
	if err := os.WriteFile(filepath.Join(directory, "ready.tmp"), []byte(properties), 0600); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(directory, "ready.tmp"), filepath.Join(directory, "ready.properties")); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-done:
		return err
	}
}
