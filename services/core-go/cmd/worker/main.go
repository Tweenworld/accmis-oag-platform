package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"accmis-oag-platform/core-go/internal/acl"
	"accmis-oag-platform/core-go/internal/config"
	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/outbox"
	"accmis-oag-platform/core-go/internal/vaultconn"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"accmis-oag-platform/core-go/internal/workflows"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	pgxvec "github.com/pgvector/pgvector-go/pgx"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
)

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func loadGRPCCredentials() (credentials.TransportCredentials, error) {
	if os.Getenv("GRPC_INSECURE") == "1" {
		return credentials.NewTLS(&tls.Config{InsecureSkipVerify: true}), nil
	}

	certFile := os.Getenv("GRPC_CLIENT_CERT_FILE")
	keyFile := os.Getenv("GRPC_CLIENT_KEY_FILE")
	caFile := os.Getenv("GRPC_CA_CERT_FILE")

	if certFile == "" || keyFile == "" || caFile == "" {
		return nil, errors.New("GRPC_CLIENT_CERT_FILE, GRPC_CLIENT_KEY_FILE, and GRPC_CA_CERT_FILE are required for mTLS (set GRPC_INSECURE=1 only for local development)")
	}

	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}

	caCert, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	caPool := x509.NewCertPool()
	if !caPool.AppendCertsFromPEM(caCert) {
		return nil, errors.New("failed to parse CA certificate")
	}

	return credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      caPool,
		MinVersion:   tls.VersionTLS12,
	}), nil
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := config.EnforceDemoGuards(os.Getenv("ENV"), os.Getenv); err != nil {
		logger.Error("startup guard failed", "err", err)
		os.Exit(1)
	}
	if err := config.EnforceSecretGuards(os.Getenv("ENV"), os.Getenv); err != nil {
		logger.Error("startup secret guard failed", "err", err)
		os.Exit(1)
	}

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		logger.Error("DATABASE_URL environment variable is required but not set")
		os.Exit(1)
	}
	dbCfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		logger.Error("parse DATABASE_URL", "err", err)
		os.Exit(1)
	}
	dbCfg.MaxConns = 20
	dbCfg.MinConns = 4
	dbCfg.MaxConnLifetime = 30 * time.Minute
	dbCfg.HealthCheckPeriod = 30 * time.Second
	dbCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		return pgxvec.RegisterTypes(ctx, conn)
	}
	pool, err := pgxpool.NewWithConfig(ctx, dbCfg)
	if err != nil {
		logger.Error("connect postgres", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	nc, err := nats.Connect(
		envOr("NATS_URL", "nats://nats:4222"),
		nats.Name("accmis-core-go-worker"),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
	)
	if err != nil {
		logger.Error("connect nats", "err", err)
		os.Exit(1)
	}
	defer func() { _ = nc.Drain() }()

	js, err := jetstream.New(nc)
	if err != nil {
		logger.Error("init jetstream", "err", err)
		os.Exit(1)
	}
	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       "ACCMIS_ACL_DLQ",
		Subjects:   []string{"accmis.acl.dlq.>"},
		Retention:  jetstream.WorkQueuePolicy,
		Storage:    jetstream.FileStorage,
		MaxAge:     7 * 24 * time.Hour,
		Duplicates: 2 * time.Minute, // Covers circuit breaker retry window (max 30s timeout + 60s interval)
	}); err != nil {
		logger.Error("provision ACCMIS_ACL_DLQ stream", "err", err)
		os.Exit(1)
	}

	grpcCreds, err := loadGRPCCredentials()
	if err != nil {
		logger.Error("load gRPC credentials", "err", err)
		os.Exit(1)
	}

	grpcConn, err := grpc.NewClient(
		envOr("RUST_VAULT_GRPC_ADDR", "crypto-vault-rust:50051"),
		grpc.WithTransportCredentials(grpcCreds),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                30 * time.Second,
			Timeout:             10 * time.Second,
			PermitWithoutStream: true,
		}),
	)
	if err != nil {
		logger.Error("create vault gRPC client", "err", err)
		os.Exit(1)
	}
	defer func() { _ = grpcConn.Close() }()

	var temporalClient client.Client
	temporalAddr := envOr("TEMPORAL_HOST_PORT", envOr("TEMPORAL_ADDRESS", "temporal:7233"))
	for backoff := 500 * time.Millisecond; backoff <= 16*time.Second; backoff *= 2 {
		temporalClient, err = client.Dial(client.Options{HostPort: temporalAddr, Namespace: "default"})
		if err == nil {
			break
		}
		logger.Warn("waiting for temporal", "addr", temporalAddr, "backoff", backoff, "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
	if err != nil {
		logger.Error("dial temporal failed", "err", err)
		os.Exit(1)
	}
	defer temporalClient.Close()

	w := worker.New(temporalClient, workflows.TaskQueueStatutoryHighPriority, worker.Options{
		MaxConcurrentActivityExecutionSize:     32,
		MaxConcurrentWorkflowTaskExecutionSize: 32,
		MaxConcurrentActivityTaskPollers:       4,
		MaxConcurrentWorkflowTaskPollers:       4,
	})
	w.RegisterWorkflow(workflows.PreliminaryInquiryWorkflow)
	w.RegisterWorkflow(workflows.SafeHarborSettlementWorkflow)
	w.RegisterWorkflow(workflows.CoGSIssuanceWorkflow)
	w.RegisterWorkflow(workflows.ArchivalLifecycleWorkflow)
	w.RegisterActivity(workflows.NewStatutoryActivities(pool, vaultpb.NewSovereignVaultServiceClient(grpcConn), acl.NewResilientAgencyGateway(js)))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"accmis-core-go-worker"}`))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		pCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "application/json")
		if pool.Ping(pCtx) != nil || !nc.IsConnected() || !vaultconn.Ready(pCtx, grpcConn) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"degraded"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	healthSrv := &http.Server{Addr: ":" + envOr("WORKER_HEALTH_PORT", "8081"), Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := healthSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("worker health server error", "err", err)
		}
	}()

	if err := w.Start(); err != nil {
		logger.Error("start temporal worker", "err", err)
		os.Exit(1)
	}

	// Starts each committed complaint's Section 53 clock (deterministic id s53-<complaint_id>).
	relay := &outbox.Relay{Pool: pool, Store: sqlcgen.New(pool), Starter: outbox.TemporalStarter{Client: temporalClient}, Logger: logger}
	go relay.Run(ctx, 2*time.Second)
	logger.Info("accmis-core-go-worker running", "queue", workflows.TaskQueueStatutoryHighPriority)

	<-ctx.Done()
	w.Stop()
	shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = healthSrv.Shutdown(shCtx)
}
