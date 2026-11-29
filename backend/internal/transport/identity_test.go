package transport

import (
	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"crypto/ed25519"
	"crypto/rand"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
	"time"
)

func TestGetIdentityUsesVerifiedSubjectWithoutDatabase(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := auth.NewIssuer(private, "test", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewVerifier(public, "test", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	token, err := issuer.Issue("verified-user", now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	f := newTestService(t, testAccess{verifier: verifier, token: token})
	identity, err := f.client.GetIdentity(f.user("forged-user"), &pb.GetIdentityRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if identity.GetParticipantId() != "verified-user" || identity.GetTokenExpiresUnixMillis() != now.Add(time.Minute).Truncate(time.Second).UnixMilli() {
		t.Fatal("identity did not match verified claims")
	}
	if _, err = f.client.GetIdentity(f.ctx, &pb.GetIdentityRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("unauthenticated identity: %v", err)
	}
}

func TestRoomNameSurvivesStateEncoding(t *testing.T) {
	f := newTestService(t)
	_, initial := f.connect(t, "alice")
	if initial.GetName() != "Lifecycle" {
		t.Fatal("room name discarded in connect snapshot")
	}
	state, err := f.client.GetRoomState(f.user("alice"), &pb.GetRoomStateRequest{RoomId: f.roomID})
	if err != nil {
		t.Fatal(err)
	}
	if state.GetName() != "Lifecycle" {
		t.Fatal("room name discarded")
	}
}
