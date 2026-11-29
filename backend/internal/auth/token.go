package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const MaxAccessLifetime = 15 * time.Minute

var ErrInvalidToken = errors.New("invalid access token")

type Identity struct {
	UserID    string
	TokenID   string
	ExpiresAt time.Time
}

type Issuer struct {
	key              ed25519.PrivateKey
	issuer, audience string
}

type Verifier struct {
	key              ed25519.PublicKey
	issuer, audience string
}

func NewIssuer(key ed25519.PrivateKey, issuer, audience string) (*Issuer, error) {
	if len(key) != ed25519.PrivateKeySize || issuer == "" || audience == "" {
		return nil, errors.New("invalid token issuer configuration")
	}
	return &Issuer{key: append(ed25519.PrivateKey(nil), key...), issuer: issuer, audience: audience}, nil
}

func NewVerifier(key ed25519.PublicKey, issuer, audience string) (*Verifier, error) {
	if len(key) != ed25519.PublicKeySize || issuer == "" || audience == "" {
		return nil, errors.New("invalid token verifier configuration")
	}
	return &Verifier{key: append(ed25519.PublicKey(nil), key...), issuer: issuer, audience: audience}, nil
}

// Issue is called only after an external account authentication step. It does
// not authenticate a user or expose a token issuance RPC by itself.
func (i *Issuer) Issue(userID string, now time.Time, lifetime time.Duration) (string, error) {
	if userID == "" || len(userID) > 128 || now.IsZero() || lifetime < time.Second || lifetime > MaxAccessLifetime {
		return "", errors.New("invalid access token request")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	claims := jwt.RegisteredClaims{Issuer: i.issuer, Audience: jwt.ClaimStrings{i.audience}, Subject: userID, ID: hex.EncodeToString(id[:]), IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(lifetime))}
	return jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(i.key)
}

func (v *Verifier) Verify(raw string, now time.Time) (Identity, error) {
	if raw == "" || len(raw) > 4096 {
		return Identity{}, ErrInvalidToken
	}
	claims := new(jwt.RegisteredClaims)
	token, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return v.key, nil }, jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}), jwt.WithIssuer(v.issuer), jwt.WithAudience(v.audience), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithTimeFunc(func() time.Time { return now }))
	if err != nil || token == nil || !token.Valid || claims.Subject == "" || len(claims.Subject) > 128 || claims.ID == "" || claims.IssuedAt == nil || claims.ExpiresAt == nil {
		return Identity{}, ErrInvalidToken
	}
	if claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time) > MaxAccessLifetime || !claims.ExpiresAt.Time.After(claims.IssuedAt.Time) {
		return Identity{}, ErrInvalidToken
	}
	return Identity{UserID: claims.Subject, TokenID: claims.ID, ExpiresAt: claims.ExpiresAt.Time}, nil
}
