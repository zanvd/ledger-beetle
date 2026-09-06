package grpcsrv

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"ledger-beetle/logging"
)

const requestIDHeader = "x-request-id"

func generateReqID() string {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], rand.Uint64())

	var id [16]byte
	hex.Encode(id[:], b[:])
	return string(id[:])
}

func reqLogger(l *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		reqID := generateReqID()
		reqLog := l.With("request_id", reqID, "method", info.FullMethod)

		if err := grpc.SetHeader(ctx, metadata.Pairs(requestIDHeader, reqID)); err != nil {
			// Losing the header costs the caller its correlation ID but
			// not the call, so the request goes on with the ID logged.
			reqLog.WarnContext(ctx, "failed to set the request ID header", "error", err)
		}

		return handler(logging.CtxWithLogger(ctx, reqLog), req)
	}
}

// recovery turns a panicking handler into an Internal status instead of
// letting it take the connection, and records the stack while it still points
// at where the panic came from.
func recovery(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (res any, err error) {
	defer func() {
		if r := recover(); r != nil {
			logging.LoggerFromContext(ctx).ErrorContext(
				ctx,
				"recovered from a panic",
				"panic", r,
				"method", info.FullMethod,
				"stack", string(debug.Stack()),
			)
			res, err = nil, status.Error(codes.Internal, "internal server error")
		}
	}()

	return handler(ctx, req)
}

// healthMethodPrefix matches every method of the health service. Those are the
// one exception to the shutdown guard: a draining server has to keep answering
// health checks, so a caller learns it is NOT_SERVING rather than getting an
// Unavailable that says nothing about why.
var healthMethodPrefix = "/" + healthpb.Health_ServiceDesc.ServiceName + "/"

func (s *Server) shutdownGuard(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if s.shuttingDown.Load() && !strings.HasPrefix(info.FullMethod, healthMethodPrefix) {
		return nil, status.Error(codes.Unavailable, "server is shutting down")
	}
	return handler(ctx, req)
}
