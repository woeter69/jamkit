package config

import (
	"errors"
	"log/slog"
	"net"
	"os"
)

type Server struct {
	DatabaseURL      string
	GRPCListen       string
	HealthListen     string
	TLSCertFile      string
	TLSKeyFile       string
	JWTPublicKeyFile string
	JWTIssuer        string
	JWTAudience      string
	LogLevel         slog.Level
}

func LoadServer() (Server, error) {
	c := Server{
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		GRPCListen:       getenv("JAMKIT_GRPC_LISTEN", "127.0.0.1:7443"),
		HealthListen:     getenv("JAMKIT_HEALTH_LISTEN", "127.0.0.1:8081"),
		TLSCertFile:      os.Getenv("JAMKIT_TLS_CERT_FILE"),
		TLSKeyFile:       os.Getenv("JAMKIT_TLS_KEY_FILE"),
		JWTPublicKeyFile: os.Getenv("JAMKIT_JWT_PUBLIC_KEY_FILE"),
		JWTIssuer:        getenv("JAMKIT_JWT_ISSUER", "appljamkit"),
		JWTAudience:      getenv("JAMKIT_JWT_AUDIENCE", "jamkit-client"),
	}
	if c.TLSCertFile == "" || c.TLSKeyFile == "" || c.JWTPublicKeyFile == "" {
		return Server{}, errors.New("TLS certificate, key, and JWT public key files are required")
	}
	if _, _, err := net.SplitHostPort(c.GRPCListen); err != nil {
		return Server{}, err
	}
	if host, _, err := net.SplitHostPort(c.HealthListen); err != nil {
		return Server{}, err
	} else if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return Server{}, errors.New("health endpoint must bind loopback")
	}
	if err := c.LogLevel.UnmarshalText([]byte(getenv("JAMKIT_LOG_LEVEL", "info"))); err != nil {
		return Server{}, err
	}
	return c, nil
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
