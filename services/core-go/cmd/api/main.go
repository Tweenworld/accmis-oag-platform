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
	"strings"
	"syscall"
	"time"

	appconfig "accmis-oag-platform/core-go/internal/config"
	"accmis-oag-platform/core-go/internal/domain"
	"accmis-oag-platform/core-go/internal/identity"
	"accmis-oag-platform/core-go/internal/scorecard"
	httptransport "accmis-oag-platform/core-go/internal/transport/http"
	"accmis-oag-platform/core-go/internal/vaultconn"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	pgxvec "github.com/pgvector/pgvector-go/pgx"
	"go.temporal.io/sdk/client"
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
	// In production, require mTLS. Allow insecure only via explicit opt-in for local dev.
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

func runHealthcheck() int {
	client := &http.Client{Timeout: 2 * time.Second}
	addr := envOr("HTTP_LISTEN_ADDR", "0.0.0.0:8081")
	port := "8081"
	if idx := strings.LastIndex(addr, ":"); idx >= 0 && idx+1 < len(addr) {
		port = addr[idx+1:]
	}
	resp, err := client.Get("http://127.0.0.1:" + port + "/readyz")
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return 0
	}
	return 1
}

func main() {
	for _, arg := range os.Args[1:] {
		if arg == "--healthcheck" {
			os.Exit(runHealthcheck())
		}
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Demo surfaces (personas, seeded certificates) must never exist on a production
	// deployment. Fail before opening any connection so the misconfiguration is obvious.
	if err := appconfig.EnforceDemoGuards(os.Getenv("ENV"), os.Getenv); err != nil {
		logger.Error("startup guard failed", "err", err)
		os.Exit(1)
	}
	if err := appconfig.EnforceSecretGuards(os.Getenv("ENV"), os.Getenv); err != nil {
		logger.Error("startup secret guard failed", "err", err)
		os.Exit(1)
	}
	if err := appconfig.EnforceIssuerGuards(os.Getenv("ENV"), os.Getenv("KEYCLOAK_ISSUER_URL"), os.Getenv("KEYCLOAK_JWKS_URL")); err != nil {
		logger.Error("startup issuer guard failed", "err", err)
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
	dbCfg.MaxConns = 25
	dbCfg.MinConns = 5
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
	vaultClient := vaultpb.NewSovereignVaultServiceClient(grpcConn)

	temporalClient, err := client.Dial(client.Options{
		HostPort:  envOr("TEMPORAL_HOST_PORT", "temporal:7233"),
		Namespace: "default",
	})
	if err != nil {
		logger.Warn("temporal dial deferred; workflow signaling disabled until available", "err", err)
	} else {
		defer temporalClient.Close()
	}

	issuer := strings.TrimRight(envOr("KEYCLOAK_ISSUER_URL", "http://keycloak:8080/realms/acc-staff"), "/")
	auth := httptransport.NewActorAuth(ctx, issuer,
		envOr("KEYCLOAK_JWKS_URL", issuer+"/protocol/openid-connect/certs"),
		envOr("KEYCLOAK_API_AUDIENCE", "accmis-core-go-api"),
	)
	router := chi.NewMux()
	router.Use(httptransport.StripActorHeaders)
	router.Use(httptransport.LimitJSONRequestBody(httptransport.MaxJSONBodyBytesFromEnv()))
	router.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"accmis-core-go-api"}`))
	})
	router.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		pCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "application/json")
		if pool.Ping(pCtx) != nil || !vaultconn.Ready(pCtx, grpcConn) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"degraded"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	config := huma.DefaultConfig("ACCMIS Sovereign API", "1.0.0")
	config.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"KeycloakBearer": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
	}
	api := humachi.New(router, config)
	hasher, err := identity.NewComplainantHasherFromEnv(appconfig.IsProduction(os.Getenv("ENV")))
	if err != nil {
		logger.Error("complainant identity hasher", "err", err)
		os.Exit(1)
	}
	tracker, err := identity.NewTrackingCodeDeriverFromEnv(appconfig.IsProduction(os.Getenv("ENV")))
	if err != nil {
		logger.Error("tracking code deriver", "err", err)
		os.Exit(1)
	}
	go scorecard.Run(ctx, pool, 5*time.Minute, 30*time.Second)

	demoMode := appconfig.Truthy(os.Getenv("DEMO_MODE")) && !appconfig.IsProduction(os.Getenv("ENV"))
	ihadrWrapper, err := domain.NewIHADRWrapperFromEnv(os.Getenv("ENV"))
	if err != nil {
		logger.Error("ihadr key wrapper", "err", err)
		os.Exit(1)
	}
	httptransport.RegisterRoutes(api, pool, auth)
	httptransport.RegisterIntakeRoutes(api, pool, hasher, tracker, auth)
	httptransport.RegisterPublicVerifyRoutes(api, pool, vaultClient)
	httptransport.RegisterPublicTrackerRoutes(api, pool, tracker)
	httptransport.RegisterExecutiveRoutes(api, pool, vaultClient, demoMode)
	httptransport.RegisterVaultRoutes(api, pool, vaultClient, temporalClient, auth)
	httptransport.RegisterSection53ServiceRoutes(api, pool, auth)
	httptransport.RegisterAdvocateReplyRoutes(api, pool, vaultClient, auth)
	httptransport.RegisterWorkbenchIHADRRoutes(api, pool, ihadrWrapper, auth)

	srv := &http.Server{
		Addr:              envOr("HTTP_LISTEN_ADDR", "0.0.0.0:8081"),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("accmis-core-go-api listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shCtx)
}
