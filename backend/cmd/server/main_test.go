package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/storage"
	"appljamkit/backend/migrations"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestTLSServerAuthenticationAndShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := auth.NewIssuer(private, "appljamkit", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewVerifier(public, "appljamkit", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	serverTLS, clientTLS, err := testTLS()
	if err != nil {
		t.Fatal(err)
	}
	grpcListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer grpcListener.Close()
	healthListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer healthListener.Close()
	var database *storage.Store
	if databaseURL := os.Getenv("JAMKIT_TEST_DATABASE_URL"); databaseURL != "" {
		conn, err := pgx.Connect(ctx, databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		err = migrations.Apply(ctx, conn)
		_ = conn.Close(ctx)
		if err != nil {
			t.Fatal(err)
		}
		database, err = storage.Open(ctx, databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		defer database.Close()
		if err := database.CheckSchema(ctx); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), grpcListener, healthListener, serverTLS, verifier, database)
	}()
	healthClient := &http.Client{Timeout: time.Second}
	response, err := healthClient.Get("http://" + healthListener.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status %d", response.StatusCode)
	}
	ready, err := healthClient.Get("http://" + healthListener.Addr().String() + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	ready.Body.Close()
	if ready.StatusCode != http.StatusOK {
		t.Fatalf("readiness status %d", ready.StatusCode)
	}

	conn, err := grpc.NewClient("passthrough:///"+grpcListener.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(clientTLS)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := pb.NewJamServiceClient(conn)
	if _, err := client.CreateRoom(ctx, &pb.CreateRoomRequest{Name: "unauthenticated"}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("missing token: %v", err)
	}
	raw, err := issuer.Issue("verified-user", time.Now(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	clientCtx, clientCancel := context.WithCancel(metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+raw, "x-demo-user", "forged-user")))
	created, err := client.CreateRoom(clientCtx, &pb.CreateRoomRequest{Name: "authenticated"})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := client.Connect(clientCtx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.RoomId, ParticipantId: "verified-user"}}}); err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if first.GetSnapshot().GetHostId() != "verified-user" {
		t.Fatalf("host: %+v", first.GetSnapshot())
	}
	library := pb.NewLibraryServiceClient(conn)
	profile, profileErr := library.GetAccount(clientCtx, &pb.GetAccountRequest{})
	if database != nil {
		if profileErr != nil {
			t.Fatal(profileErr)
		}
		if profile.GetAccount().GetParticipantId() != "verified-user" {
			t.Fatal("durable identity trusted forged header")
		}
	} else if status.Code(profileErr) != codes.FailedPrecondition {
		t.Fatalf("unconfigured durable API: %v", profileErr)
	}
	if database != nil {
		database.Close()
		unavailable, err := healthClient.Get("http://" + healthListener.Addr().String() + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		unavailable.Body.Close()
		if unavailable.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("closed database readiness: %d", unavailable.StatusCode)
		}
	}

	healthClient.CloseIdleConnections()
	clientCancel()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("server did not stop")
	}
}

func testTLS() (tls.Certificate, *tls.Config, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private}, &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13}, nil
}
