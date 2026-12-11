package vaultconn

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	pb "google.golang.org/grpc/health/grpc_health_v1"
)

func TestReadyChecksAuthenticatedTransport(t *testing.T) {
	fixture := httptest.NewTLSServer(nil)
	cert := fixture.TLS.Certificates[0]
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	fixture.Close()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAnyClientCert})))
	hs := health.NewServer()
	pb.RegisterHealthServer(server, hs)
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)
	for _, tc := range []struct{ clientCert, serving, want bool }{{true, true, true}, {true, false, false}, {false, true, false}} {
		state := pb.HealthCheckResponse_NOT_SERVING
		if tc.serving {
			state = pb.HealthCheckResponse_SERVING
		}
		hs.SetServingStatus("", state)
		cfg := &tls.Config{RootCAs: roots}
		if tc.clientCert {
			cfg.Certificates = []tls.Certificate{cert}
		}
		conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(cfg)))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		got := Ready(ctx, conn)
		cancel()
		_ = conn.Close()
		if got != tc.want {
			t.Errorf("client cert=%v serving=%v: got %v", tc.clientCert, tc.serving, got)
		}
	}
}
