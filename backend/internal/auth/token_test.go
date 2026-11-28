package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestEd25519AccessTokenValidation(t *testing.T) {
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := NewIssuer(private, "appljamkit", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := NewVerifier(pub, "appljamkit", "jamkit-client")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	raw, err := issuer.Issue("user-1", now, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := verifier.Verify(raw, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if identity.UserID != "user-1" || identity.TokenID == "" {
		t.Fatalf("identity: %+v", identity)
	}
	for _, candidate := range []string{raw + "tampered", raw[:len(raw)-1] + "!"} {
		if _, err := verifier.Verify(candidate, now); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("tampered token: %v", err)
		}
	}
	if _, err := verifier.Verify(raw, now.Add(6*time.Minute)); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expired: %v", err)
	}
	wrongAudience, err := NewVerifier(pub, "appljamkit", "other-client")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongAudience.Verify(raw, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("audience: %v", err)
	}
	hmacToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Subject: "user-1", Issuer: "appljamkit", Audience: jwt.ClaimStrings{"jamkit-client"}, ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute))}).SignedString([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(hmacToken, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("algorithm confusion: %v", err)
	}
	if _, err := issuer.Issue("user-1", now, MaxAccessLifetime+time.Second); err == nil {
		t.Fatal("accepted overlong lifetime")
	}
	if _, err := issuer.Issue("user-1", now, time.Millisecond); err == nil {
		t.Fatal("accepted subsecond lifetime")
	}
}
