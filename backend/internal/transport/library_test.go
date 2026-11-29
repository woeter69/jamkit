package transport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"math"
	"net"
	"testing"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/storage"
	"appljamkit/backend/internal/testdb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func libraryKeys(t *testing.T) (*auth.Issuer, *auth.Verifier) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := auth.NewIssuer(private, "test-issuer", "test-client")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewVerifier(public, "test-issuer", "test-client")
	if err != nil {
		t.Fatal(err)
	}
	return issuer, verifier
}
func libraryContext(t *testing.T, ctx context.Context, issuer *auth.Issuer, user string) context.Context {
	t.Helper()
	token, err := issuer.Issue(user, time.Now(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+token, "x-demo-user", "forged"))
}
func libraryClients(t *testing.T, ctx context.Context, store *storage.Store, verifier *auth.Verifier) (pb.LibraryServiceClient, pb.JamServiceClient, func()) {
	t.Helper()
	service, err := NewAuthenticatedServer(ctx, time.Now, verifier)
	if err != nil {
		t.Fatal(err)
	}
	library, err := NewLibraryServer(service, store)
	if err != nil {
		t.Fatal(err)
	}
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	pb.RegisterJamServiceServer(server, service)
	pb.RegisterLibraryServiceServer(server, library)
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///library", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	stop := func() { _ = conn.Close(); server.Stop() }
	t.Cleanup(stop)
	return pb.NewLibraryServiceClient(conn), pb.NewJamServiceClient(conn), stop
}
func requireCode(t *testing.T, err error, code codes.Code) {
	t.Helper()
	if status.Code(err) != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}
func TestLibraryRequiresVerifiedIdentityAndConfiguredStorage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := NewLibraryServer(NewDemoServer(ctx, time.Now, "shared"), nil); err == nil {
		t.Fatal("durable data enabled with impersonable demo identity")
	}
	issuer, verifier := libraryKeys(t)
	client, _, _ := libraryClients(t, ctx, nil, verifier)
	_, err := client.GetAccount(ctx, &pb.GetAccountRequest{})
	requireCode(t, err, codes.Unauthenticated)
	_, err = client.GetAccount(libraryContext(t, ctx, issuer, "alice"), &pb.GetAccountRequest{})
	requireCode(t, err, codes.FailedPrecondition)
}
func TestLibraryRPCsPersistAndEnforceOwnership(t *testing.T) {
	ctx, url := testdb.Open(t)
	store, err := storage.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	issuer, verifier := libraryKeys(t)
	client, jam, stop := libraryClients(t, ctx, store, verifier)
	alice, bob := libraryContext(t, ctx, issuer, "alice"), libraryContext(t, ctx, issuer, "bob")
	_, err = client.GetAccount(ctx, &pb.GetAccountRequest{})
	requireCode(t, err, codes.Unauthenticated)
	enrolled, err := client.GetAccount(alice, &pb.GetAccountRequest{})
	if err != nil {
		t.Fatal(err)
	}
	account := enrolled.GetAccount()
	if account.GetId() == "" || account.GetParticipantId() != "alice" || account.GetPreferencesRevision() != 1 {
		t.Fatalf("account: %v", account)
	}
	updated, err := client.UpdatePreferences(alice, &pb.UpdatePreferencesRequest{Preferences: &pb.Preferences{Theme: pb.Theme_THEME_DARK}, ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if updated.GetAccount().GetPreferencesRevision() != 2 {
		t.Fatal(updated)
	}
	_, err = client.UpdatePreferences(alice, &pb.UpdatePreferencesRequest{Preferences: &pb.Preferences{Theme: pb.Theme_THEME_LIGHT}, ExpectedRevision: 1})
	requireCode(t, err, codes.Aborted)
	_, err = client.UpdatePreferences(alice, &pb.UpdatePreferencesRequest{Preferences: &pb.Preferences{Theme: pb.Theme_THEME_DARK}, ExpectedRevision: math.MaxUint64})
	requireCode(t, err, codes.InvalidArgument)
	_, err = client.UpdatePreferences(alice, &pb.UpdatePreferencesRequest{ExpectedRevision: 2})
	requireCode(t, err, codes.InvalidArgument)
	id := "e201b566-5d0d-4d52-aedd-2d55af8d7f25"
	saved, err := client.SaveRoom(alice, &pb.SaveRoomRequest{Id: id, Name: "Friday", CollaborativePlayback: true})
	if err != nil {
		t.Fatal(err)
	}
	if saved.GetRoom().GetRevision() != 1 {
		t.Fatal(saved)
	}
	retry, err := client.SaveRoom(alice, &pb.SaveRoomRequest{Id: id, Name: "Friday", CollaborativePlayback: true})
	if err != nil || retry.GetRoom().GetRevision() != 1 {
		t.Fatalf("create retry: %v %v", retry, err)
	}
	_, err = client.SaveRoom(bob, &pb.SaveRoomRequest{Id: id, Name: "stolen"})
	requireCode(t, err, codes.NotFound)
	_, err = client.GetSavedRoom(bob, &pb.GetSavedRoomRequest{Id: id})
	requireCode(t, err, codes.NotFound)
	_, err = client.OpenSavedRoom(bob, &pb.OpenSavedRoomRequest{Id: id, RequestId: "first-open"})
	requireCode(t, err, codes.NotFound)
	_, err = client.DeleteSavedRoom(bob, &pb.DeleteSavedRoomRequest{Id: id, ExpectedRevision: 1})
	requireCode(t, err, codes.NotFound)
	listed, err := client.ListSavedRooms(bob, &pb.ListSavedRoomsRequest{})
	if err != nil || len(listed.GetRooms()) != 0 {
		t.Fatalf("other user's list: %v %v", listed, err)
	}
	_, err = client.OpenSavedRoom(alice, &pb.OpenSavedRoomRequest{Id: id})
	requireCode(t, err, codes.InvalidArgument)
	_, err = client.SaveRoom(alice, &pb.SaveRoomRequest{Id: "invalid", Name: "Invalid"})
	requireCode(t, err, codes.InvalidArgument)

	opened, err := client.OpenSavedRoom(alice, &pb.OpenSavedRoomRequest{Id: id, RequestId: "first-open"})
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := client.OpenSavedRoom(alice, &pb.OpenSavedRoomRequest{Id: id, RequestId: "first-open"})
	if err != nil {
		t.Fatal(err)
	}
	if repeated.GetRoom().GetRoomId() != opened.GetRoom().GetRoomId() {
		t.Fatal("lost reply retry created another room")
	}
	type openOutcome struct {
		response *pb.OpenSavedRoomResponse
		err      error
	}
	openResults := make(chan openOutcome, 8)
	for i := 0; i < 8; i++ {
		go func() {
			response, err := client.OpenSavedRoom(alice, &pb.OpenSavedRoomRequest{Id: id, RequestId: "concurrent-open"})
			openResults <- openOutcome{response, err}
		}()
	}
	var concurrentID string
	for i := 0; i < 8; i++ {
		outcome := <-openResults
		if outcome.err != nil {
			t.Fatal(outcome.err)
		}
		response := outcome.response
		if concurrentID == "" {
			concurrentID = response.GetRoom().GetRoomId()
		}
		if response.GetRoom().GetRoomId() != concurrentID {
			t.Fatal("concurrent retry created multiple rooms")
		}
	}
	_, err = client.OpenSavedRoom(alice, &pb.OpenSavedRoomRequest{Id: "e201b566-5d0d-4d52-aedd-2d55af8d7f26", RequestId: "first-open"})
	requireCode(t, err, codes.Aborted)

	openedAgain, err := client.OpenSavedRoom(alice, &pb.OpenSavedRoomRequest{Id: id, RequestId: "second-open"})
	if err != nil {
		t.Fatal(err)
	}
	if opened.GetRoom().GetRoomId() == id || opened.GetRoom().GetRoomId() == openedAgain.GetRoom().GetRoomId() {
		t.Fatal("saved definition reused an active session")
	}
	stream, err := jam.Connect(alice)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.ClientEvent{Payload: &pb.ClientEvent_Hello{Hello: &pb.ConnectHello{RoomId: opened.GetRoom().GetRoomId(), ParticipantId: account.GetParticipantId()}}}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.GetSnapshot().GetQueue().GetItems()) != 0 || !snapshot.GetSnapshot().GetCollaborativePlayback() {
		t.Fatalf("saved room did not open with fresh state and saved mode: %v", snapshot)
	}
	if err := stream.Send(&pb.ClientEvent{RequestId: "end-opened", ExpectedStateVersion: snapshot.GetSnapshot().GetStateVersion(), Payload: &pb.ClientEvent_EndRoom{EndRoom: &pb.EndRoom{}}}); err != nil {
		t.Fatal(err)
	}
	recvEvent(t, stream, func(e *pb.ServerEvent) bool { return e.GetRoomEnded() != nil })
	closedRetry, err := client.OpenSavedRoom(alice, &pb.OpenSavedRoomRequest{Id: id, RequestId: "first-open"})
	if err != nil {
		t.Fatal(err)
	}
	if closedRetry.GetRoom().GetRoomId() != opened.GetRoom().GetRoomId() {
		t.Fatal("retry resurrected an ended room")
	}

	// Restart both transports and the pool. Durable data survives; active rooms do not.
	stop()
	store.Close()
	reopened, err := storage.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	client, jam, _ = libraryClients(t, ctx, reopened, verifier)
	reloaded, err := client.GetAccount(alice, &pb.GetAccountRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.GetAccount().GetId() != account.GetId() || reloaded.GetAccount().GetPreferences().GetTheme() != pb.Theme_THEME_DARK {
		t.Fatal("account was not durable")
	}
	listed, err = client.ListSavedRooms(alice, &pb.ListSavedRoomsRequest{})
	if err != nil || len(listed.GetRooms()) != 1 {
		t.Fatalf("saved definitions restart: %v %v", listed, err)
	}
	_, err = jam.GetRoomState(alice, &pb.GetRoomStateRequest{RoomId: opened.GetRoom().GetRoomId()})
	requireCode(t, err, codes.NotFound)
	edited, err := client.SaveRoom(alice, &pb.SaveRoomRequest{Id: id, Name: "Saturday", ExpectedRevision: 1})
	if err != nil || edited.GetRoom().GetRevision() != 2 {
		t.Fatalf("edit: %v %v", edited, err)
	}
	_, err = client.DeleteSavedRoom(alice, &pb.DeleteSavedRoomRequest{Id: id, ExpectedRevision: 1})
	requireCode(t, err, codes.Aborted)
	_, err = client.DeleteSavedRoom(alice, &pb.DeleteSavedRoomRequest{Id: id, ExpectedRevision: 2})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetSavedRoom(alice, &pb.GetSavedRoomRequest{Id: id})
	requireCode(t, err, codes.NotFound)
}
