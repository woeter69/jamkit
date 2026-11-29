package transport

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

type admissionFixture struct {
	ctx       context.Context
	issuer    *auth.Issuer
	admission *RPCAdmission
	service   *Service
	jam       pb.JamServiceClient
	other     pb.JamServiceClient
	library   pb.LibraryServiceClient
}

func newAdmissionFixture(t *testing.T, ipPolicy, accountPolicy requestPolicy) *admissionFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	issuer, verifier := libraryKeys(t)
	service, err := NewAuthenticatedServer(ctx, time.Now, verifier)
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewRPCAdmission(service)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a.ips = newRequestLimiter(ipPolicy, func() time.Time { return now })
	a.accounts = newRequestLimiter(accountPolicy, func() time.Time { return now })
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})), grpc.ChainUnaryInterceptor(a.Unary), grpc.ChainStreamInterceptor(a.Stream))
	library, err := NewLibraryServer(service, nil)
	if err != nil {
		t.Fatal(err)
	}
	pb.RegisterJamServiceServer(server, service)
	pb.RegisterLibraryServiceServer(server, library)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { cancel(); server.Stop() })
	clients := make([]*grpc.ClientConn, 2)
	for i := range clients {
		clients[i], err = grpc.NewClient("passthrough:///"+listener.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: "127.0.0.1"})))
		if err != nil {
			t.Fatal(err)
		}
		conn := clients[i]
		t.Cleanup(func() { _ = conn.Close() })
	}
	return &admissionFixture{ctx: ctx, issuer: issuer, admission: a, service: service, jam: pb.NewJamServiceClient(clients[0]), other: pb.NewJamServiceClient(clients[1]), library: pb.NewLibraryServiceClient(clients[1])}
}

func (f *admissionFixture) user(t *testing.T, subject, forwarded string) context.Context {
	t.Helper()
	token, err := f.issuer.Issue(subject, time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return metadata.NewOutgoingContext(f.ctx, metadata.Pairs("authorization", "Bearer "+token, "x-demo-user", forwarded, "x-forwarded-for", forwarded, "forwarded", "for="+forwarded))
}

func TestRPCAdmissionTLSBudgetsSpanServicesTokensAndConnections(t *testing.T) {
	ipPolicy := requestPolicy{rate: 1, burst: 5, concurrent: 8, keys: 4, idle: time.Minute}
	accountPolicy := requestPolicy{rate: 1, burst: 3, concurrent: 4, keys: 4, idle: time.Minute}
	f := newAdmissionFixture(t, ipPolicy, accountPolicy)
	alice := f.user(t, "alice", "192.0.2.1")
	identity, err := f.jam.GetIdentity(alice, &pb.GetIdentityRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if identity.GetParticipantId() != "alice" {
		t.Fatal("forged identity")
	}
	_, err = f.library.GetAccount(alice, &pb.GetAccountRequest{})
	requireCode(t, err, codes.FailedPrecondition)
	rotated := f.user(t, "alice", "192.0.2.2")
	_, err = f.other.GetIdentity(rotated, &pb.GetIdentityRequest{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.jam.CreateRoom(rotated, &pb.CreateRoomRequest{Name: "must not be created"})
	requireCode(t, err, codes.ResourceExhausted)
	f.service.mu.Lock()
	rooms := len(f.service.rooms)
	f.service.mu.Unlock()
	if rooms != 0 {
		t.Fatal("rejected mutation reached room registry")
	}
	_, err = f.other.GetIdentity(f.user(t, "bob", "192.0.2.3"), &pb.GetIdentityRequest{})
	if err != nil {
		t.Fatal("independent account rejected", err)
	}
	_, err = f.other.GetIdentity(f.ctx, &pb.GetIdentityRequest{})
	requireCode(t, err, codes.ResourceExhausted)
	f.admission.ips.mu.Lock()
	ips := len(f.admission.ips.buckets)
	active := f.admission.ips.buckets["127.0.0.1"].active
	f.admission.ips.mu.Unlock()
	if ips != 1 || active != 0 {
		t.Fatalf("connections/forwarding headers split peer quota or leaked slots: %d %d", ips, active)
	}
}

func TestRPCAdmissionTLSStreamCancellationReleasesSharedAccountSlot(t *testing.T) {
	ipPolicy := requestPolicy{rate: 1, burst: 100, concurrent: 8, keys: 4, idle: time.Minute}
	accountPolicy := requestPolicy{rate: 1, burst: 100, concurrent: 1, keys: 4, idle: time.Minute}
	f := newAdmissionFixture(t, ipPolicy, accountPolicy)
	alice := f.user(t, "alice", "192.0.2.1")
	created, err := f.jam.CreateRoom(alice, &pb.CreateRoomRequest{Name: "limited stream"})
	if err != nil {
		t.Fatal(err)
	}
	streamCtx, cancel := context.WithCancel(alice)
	defer cancel()
	stream, err := f.jam.Connect(streamCtx)
	if err != nil {
		t.Fatal(err)
	}
	err = stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: created.RoomId, ParticipantId: "alice"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stream.Recv(); err != nil {
		t.Fatal(err)
	}
	_, err = f.other.GetIdentity(alice, &pb.GetIdentityRequest{})
	requireCode(t, err, codes.ResourceExhausted)
	second, err := f.other.Connect(alice)
	if err != nil {
		t.Fatal(err)
	}
	_, err = second.Recv()
	requireCode(t, err, codes.ResourceExhausted)
	_, err = f.other.GetIdentity(f.user(t, "bob", "192.0.2.2"), &pb.GetIdentityRequest{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.admission.accounts.mu.Lock()
		active := f.admission.accounts.buckets["alice"].active
		f.admission.accounts.mu.Unlock()
		if active == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream cancellation leaked account slot")
		}
		time.Sleep(time.Millisecond)
	}
	_, err = f.jam.GetIdentity(alice, &pb.GetIdentityRequest{})
	if err != nil {
		t.Fatal("slot not reusable", err)
	}
}
