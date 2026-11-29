package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func TestStandaloneServerProcessLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("subprocess integration test")
	}
	root := t.TempDir()
	build := func(name string) string {
		t.Helper()
		path := filepath.Join(root, name)
		cmd := exec.Command("go", "build", "-o", path, "../"+name)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v: %s", name, err, output)
		}
		return path
	}
	server, loadtest, credentials := build("server"), build("loadtest"), build("devcredentials")
	credsDir := filepath.Join(root, "creds")
	if output, err := exec.Command(credentials, "-out", credsDir, "-user", "load-admin", "-token-out", filepath.Join(root, "admin.token")).CombinedOutput(); err != nil {
		t.Fatalf("credentials: %v: %s", err, output)
	}
	port := func() string {
		t.Helper()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := listener.Addr().String()
		_ = listener.Close()
		return addr
	}
	grpcAddr, healthAddr := port(), port()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, server)
	cmd.Env = append(os.Environ(), "JAMKIT_GRPC_LISTEN="+grpcAddr, "JAMKIT_HEALTH_LISTEN="+healthAddr, "JAMKIT_TLS_CERT_FILE="+filepath.Join(credsDir, "tls-server.pem"), "JAMKIT_TLS_KEY_FILE="+filepath.Join(credsDir, "tls-server.key"), "JAMKIT_JWT_PUBLIC_KEY_FILE="+filepath.Join(credsDir, "jwt-public.pem"))
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	client := &http.Client{Timeout: 100 * time.Millisecond}
	ready := false
	for i := 0; i < 100; i++ {
		response, err := client.Get("http://" + healthAddr + "/healthz")
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("standalone server did not start: %s", logs.String())
	}
	output, err := exec.CommandContext(ctx, loadtest, "-addr", grpcAddr, "-ca", filepath.Join(credsDir, "tls-ca.pem"), "-signing-key", filepath.Join(credsDir, "jwt-private.pem"), "-rooms", "2", "-participants", "4", "-operations", "20", "-probes", "2").CombinedOutput()
	if err != nil {
		t.Fatalf("standalone load failed: %v: %s", err, output)
	}
	var result report
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatalf("load output: %v: %s", err, output)
	}
	if result.Connections != 8 || result.QueueOperations != 40 || result.Deliveries != 160 || result.ClockProbes != 16 {
		t.Fatalf("incomplete standalone load result: %+v", result)
	}
}

func TestLoadGeneratorTLSFanout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	keyPath := filepath.Join(root, "signing.pem")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	tlsPublic, tlsPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, tlsPublic, tlsPrivate)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(root, "server.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0600); err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewVerifier(public, "appljamkit", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	service, err := transport.NewAuthenticatedServer(ctx, time.Now, verifier)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{certDER}, PrivateKey: tlsPrivate}}, MinVersion: tls.VersionTLS13})))
	pb.RegisterJamServiceServer(server, service)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	o := options{addr: listener.Addr().String(), cert: certPath, signingKey: keyPath, issuer: "appljamkit", audience: "jamkit-client", rooms: 2, participants: 4, operations: 100, probes: 5, timeout: 10 * time.Second, interval: 50 * time.Millisecond}
	result, err := run(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if result.Rooms != 2 || result.Connections != 8 || result.QueueOperations != 200 || result.Deliveries != 800 || result.ClockProbes != 40 || result.FanoutP50Micros > result.FanoutP95Micros || result.FanoutP95Micros > result.FanoutP99Micros || result.ClockRTTP50Micros > result.ClockRTTP95Micros || result.ClockRTTP95Micros > result.ClockRTTP99Micros {
		t.Fatalf("invalid load report: %+v", result)
	}
}

func TestLoadGeneratorRejectsUnboundedWorkload(t *testing.T) {
	o := options{addr: "127.0.0.1:7443", cert: "cert", signingKey: "key", issuer: "issuer", audience: "audience", rooms: 129, participants: 1, operations: 1, timeout: time.Second}
	if err := validate(o); err == nil {
		t.Fatal("accepted too many rooms")
	}
}
