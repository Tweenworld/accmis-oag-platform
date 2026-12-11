// Package vaultconn owns the client-side link to the Rust crypto vault.
package vaultconn

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
)

// DialFromEnv opens an mTLS gRPC connection to the vault using the same
// environment contract as cmd/api and cmd/worker:
//
//	GRPC_CLIENT_CERT_FILE, GRPC_CLIENT_KEY_FILE, GRPC_CA_CERT_FILE
//
// GRPC_INSECURE=1 is the explicit local-development opt-in and must never be set
// on a deployed process.
func DialFromEnv(addr string) (*grpc.ClientConn, error) {
	creds, err := credentialsFromEnv()
	if err != nil {
		return nil, err
	}
	return grpc.NewClient(
		addr,
		grpc.WithTransportCredentials(creds),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                30 * time.Second,
			Timeout:             10 * time.Second,
			PermitWithoutStream: true,
		}),
	)
}

func credentialsFromEnv() (credentials.TransportCredentials, error) {
	if os.Getenv("GRPC_INSECURE") == "1" {
		return credentials.NewTLS(&tls.Config{InsecureSkipVerify: true}), nil //nolint:gosec // explicit local opt-in
	}

	certFile := os.Getenv("GRPC_CLIENT_CERT_FILE")
	keyFile := os.Getenv("GRPC_CLIENT_KEY_FILE")
	caFile := os.Getenv("GRPC_CA_CERT_FILE")
	if certFile == "" || keyFile == "" || caFile == "" {
		return nil, errors.New("GRPC_CLIENT_CERT_FILE, GRPC_CLIENT_KEY_FILE and GRPC_CA_CERT_FILE are required for vault mTLS (GRPC_INSECURE=1 is for local development only)")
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
		return nil, errors.New("failed to parse vault CA certificate")
	}
	return credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      caPool,
		MinVersion:   tls.VersionTLS12,
	}), nil
}
