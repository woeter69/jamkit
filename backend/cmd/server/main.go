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
	"appljamkit/backend/internal/storage"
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
	var database *storage.Store
	if cfg.DatabaseURL != "" {
		connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		database, err = storage.Open(connectCtx, cfg.DatabaseURL)
		if err != nil {
			cancel()
			return errors.New("database connection failed")
		}
		defer database.Close()
		err = database.CheckSchema(connectCtx)
		cancel()
		if err != nil {
			return err
		}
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
	return serve(ctx, logger, listener, healthListener, cert, verifier, database)
}

func serve(parent context.Context, logger *slog.Logger, listener, healthListener net.Listener, cert tls.Certificate, verifier *auth.Verifier, databases ...*storage.Store) error {
	return serveWithClock(parent, logger, listener, healthListener, cert, verifier, newClockFence(nil), databases...)
}

func serveWithClock(parent context.Context, logger *slog.Logger, listener, healthListener net.Listener, cert tls.Certificate, verifier *auth.Verifier, fence *clockFence, databases ...*storage.Store) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	service, err := transport.NewAuthenticatedServer(ctx, time.Now, verifier)
	if err != nil {
		return err
	}
	admission, err := transport.NewRPCAdmission(service)
	if err != nil {
		return err
	}
	grpcServer := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}})), grpc.MaxRecvMsgSize(64*1024), grpc.MaxSendMsgSize(64*1024), grpc.ChainUnaryInterceptor(fence.unary, admission.Unary), grpc.ChainStreamInterceptor(fence.stream, admission.Stream))
	pb.RegisterJamServiceServer(grpcServer, service)
	var database *storage.Store
	if len(databases) > 0 {
		database = databases[0]
	}
	library, err := transport.NewLibraryServer(service, database)
	if err != nil {
		return err
	}
	pb.RegisterLibraryServiceServer(grpcServer, library)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if fence.check() != nil {
			http.Error(w, "server clock unavailable", http.StatusServiceUnavailable)
			return
		}
		if database == nil {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("demo: no database configured\n"))
			return
		}
		checkCtx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := database.Ping(checkCtx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	healthServer := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	serveErr := make(chan error, 2)
	go func() { serveErr <- grpcServer.Serve(listener) }()
	go func() { serveErr <- healthServer.Serve(healthListener) }()
	go fence.watch(ctx)
	logger.Info("server listening", "grpc", listener.Addr().String(), "health", healthListener.Addr().String())
	var shutdownCause error
	select {
	case <-ctx.Done():
	case <-fence.done:
		shutdownCause = errClockDiscontinuity
	case err := <-serveErr:
		if !errors.Is(err, grpc.ErrServerStopped) && !errors.Is(err, http.ErrServerClosed) {
			shutdownCause = err
		}
	}
	cancel()
	// A latched clock failure is fatal even if a signal or listener error won
	// the select. Do not drain playback traffic against an invalid timeline.
	select {
	case <-fence.done:
		shutdownCause = errClockDiscontinuity
		grpcServer.Stop()
	default:
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := shutdownServers(shutdownCtx, grpcServer, healthServer, logger); err != nil && shutdownCause == nil {
		shutdownCause = err
	}
	logger.Info("server shutdown complete")
	return shutdownCause
}

type grpcStopper interface {
	GracefulStop()
	Stop()
}

// Drain both listeners concurrently so one cannot consume the other's grace
// period. Expiry triggers a bounded force close of remaining connections.
func shutdownServers(ctx context.Context, rpc grpcStopper, health *http.Server, logger *slog.Logger) error {
	grpcDone := make(chan struct{})
	healthDone := make(chan error, 1)
	go func() { rpc.GracefulStop(); close(grpcDone) }()
	go func() { healthDone <- health.Shutdown(ctx) }()
	select {
	case <-grpcDone:
	case <-ctx.Done():
		logger.Warn("forcing gRPC shutdown")
		rpc.Stop()
		<-grpcDone
	}
	if err := <-healthDone; err != nil {
		logger.Warn("forcing health server shutdown")
		closeErr := health.Close()
		if closeErr != nil && !errors.Is(closeErr, http.ErrServerClosed) {
			return closeErr
		}
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			return err
		}
	}
	return nil
}
