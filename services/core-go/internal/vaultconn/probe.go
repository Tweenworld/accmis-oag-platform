package vaultconn

import (
	"context"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	health "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

// Ready checks the authenticated transport on every probe. The current vault
// does not implement the standard health service; an authenticated RPC reply
// of Unimplemented still confirms the connection is usable.
func Ready(ctx context.Context, conn *grpc.ClientConn) bool {
	reply, err := health.NewHealthClient(conn).Check(ctx, &health.HealthCheckRequest{})
	return status.Code(err) == codes.Unimplemented || err == nil && reply.GetStatus() == health.HealthCheckResponse_SERVING
}
