package main

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	pb "appljamkit/backend/gen/appljamkit/v1"
	"appljamkit/backend/internal/auth"
	"appljamkit/backend/internal/config"
	"appljamkit/backend/internal/transport"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.LoadServer()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	public, err := auth.ReadPublicKey(cfg.JWTPublicKeyFile)
	if err != nil {
		return err
	}
	verifier, err := auth.NewVerifier(public, cfg.JWTIssuer, cfg.JWTAudience)
	if err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.GRPCListen)
	if err != nil {
		return err
	}
	defer listener.Close()
	healthListener, err := net.Listen("tcp", cfg.HealthListen)
	if err != nil {
		return err
	}
	defer healthListener.Close()
	return serve(ctx, logger, listener, healthListener, cert, verifier)
}

func serve(parent context.Context, logger *slog.Logger, listener, healthListener net.Listener, cert tls.Certificate, verifier *auth.Verifier) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	service, err := transport.NewAuthenticatedServer(ctx, time.Now, verifier)
	if err != nil {
		return err
	}
	grpcServer := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}})), grpc.MaxRecvMsgSize(64*1024), grpc.MaxSendMsgSize(64*1024))
	pb.RegisterJamServiceServer(grpcServer, service)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	healthServer := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	serveErr := make(chan error, 2)
	go func() { serveErr <- grpcServer.Serve(listener) }()
	go func() { serveErr <- healthServer.Serve(healthListener) }()
	logger.Info("server listening", "grpc", listener.Addr().String(), "health", healthListener.Addr().String())
	var shutdownCause error
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		if !errors.Is(err, grpc.ErrServerStopped) && !errors.Is(err, http.ErrServerClosed) {
			shutdownCause = err
		}
	}
	cancel()
	shutdownCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	grpcDone := make(chan struct{})
	go func() { grpcServer.GracefulStop(); close(grpcDone) }()
	select {
	case <-grpcDone:
	case <-shutdownCtx.Done():
		grpcServer.Stop()
		<-grpcDone
	}
	if err := healthServer.Shutdown(shutdownCtx); err != nil && shutdownCause == nil {
		shutdownCause = err
	}
	logger.Info("server shutdown complete")
	return shutdownCause
}
