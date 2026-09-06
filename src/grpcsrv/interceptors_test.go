package grpcsrv

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"ledger-beetle/logging"
)

const reqIDLen = 16

const testMethod = "/ledger.v1.AccountService/ListAccounts"

func TestGenerateReqID(t *testing.T) {
	const n = 1000

	seen := make(map[string]struct{}, n)
	zeros := 0

	for range n {
		id := generateReqID()

		if len(id) != reqIDLen {
			t.Fatalf("expected a %d character ID, got %d (%q)", reqIDLen, len(id), id)
		}
		if _, err := hex.DecodeString(id); err != nil {
			t.Fatalf("ID %q is not valid hex: %v", id, err)
		}
		if id == strings.Repeat("0", reqIDLen) {
			zeros++
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate request ID %q within %d calls", id, n)
		}
		seen[id] = struct{}{}
	}

	// The regression this guards: a broken entropy source used to leave the
	// ID buffer untouched, so every request got the same all-zero ID.
	if zeros == n {
		t.Errorf("every one of the %d IDs was all zeros", n)
	}
	if len(seen) != n {
		t.Errorf("expected %d unique IDs, got %d", n, len(seen))
	}
}

func TestReqLogger_SetsRequestIDHeaderAndContextLogger(t *testing.T) {
	base := slog.New(slog.NewTextHandler(io.Discard, nil))

	var gotCtxLogger *slog.Logger
	called := false
	handler := func(ctx context.Context, req any) (any, error) {
		called = true
		gotCtxLogger = logging.LoggerFromContext(ctx)
		return "ok", nil
	}

	stream := &fakeServerTransportStream{method: testMethod}
	res, err := reqLogger(base)(streamCtx(stream), nil, unaryInfo(), handler)

	if !called {
		t.Fatal("expected the next handler to be invoked")
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res != "ok" {
		t.Errorf("expected the handler's response to be returned, got %v", res)
	}

	assertRequestIDHeader(t, stream)

	if gotCtxLogger == nil {
		t.Fatal("expected a logger in the request context")
	}
	if gotCtxLogger == base {
		t.Error("expected the context logger to be decorated with request attributes")
	}
	if gotCtxLogger == slog.Default() {
		t.Error("expected the context logger to come from reqLogger, not slog.Default()")
	}
}

func TestReqLogger_SetsRequestIDHeaderOnHandlerError(t *testing.T) {
	base := slog.New(slog.NewTextHandler(io.Discard, nil))
	wantErr := status.Error(codes.NotFound, "missing")

	handler := func(ctx context.Context, req any) (any, error) {
		return nil, wantErr
	}

	stream := &fakeServerTransportStream{method: testMethod}
	res, err := reqLogger(base)(streamCtx(stream), nil, unaryInfo(), handler)

	if !errors.Is(err, wantErr) {
		t.Fatalf("expected error %v, got %v", wantErr, err)
	}
	if res != nil {
		t.Errorf("expected a nil response, got %v", res)
	}

	assertRequestIDHeader(t, stream)
}

func TestReqLogger_UsesDistinctIDPerRequest(t *testing.T) {
	base := slog.New(slog.NewTextHandler(io.Discard, nil))
	interceptor := reqLogger(base)
	handler := func(ctx context.Context, req any) (any, error) { return nil, nil }

	first := &fakeServerTransportStream{method: testMethod}
	if _, err := interceptor(streamCtx(first), nil, unaryInfo(), handler); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	second := &fakeServerTransportStream{method: testMethod}
	if _, err := interceptor(streamCtx(second), nil, unaryInfo(), handler); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	a := assertRequestIDHeader(t, first)
	b := assertRequestIDHeader(t, second)
	if a == b {
		t.Errorf("expected distinct request IDs across requests, both were %q", a)
	}
}

func TestReqLogger_ServesRequestWhenSetHeaderFails(t *testing.T) {
	base := slog.New(slog.NewTextHandler(io.Discard, nil))

	var gotCtxLogger *slog.Logger
	handler := func(ctx context.Context, req any) (any, error) {
		gotCtxLogger = logging.LoggerFromContext(ctx)
		return "ok", nil
	}

	stream := &fakeServerTransportStream{
		method:         testMethod,
		setHeaderError: errors.New("headers already sent"),
	}
	res, err := reqLogger(base)(streamCtx(stream), nil, unaryInfo(), handler)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res != "ok" {
		t.Errorf("expected the handler's response to be returned, got %v", res)
	}
	if gotCtxLogger == nil {
		t.Error("expected the request to still be served with a context logger")
	}
}

func TestShutdownGuard_BlocksWhenShuttingDown(t *testing.T) {
	s := &Server{}
	s.shuttingDown.Store(true)

	called := false
	handler := func(ctx context.Context, req any) (any, error) {
		called = true
		return "ok", nil
	}

	res, err := s.shutdownGuard(context.Background(), nil, unaryInfo(), handler)

	if called {
		t.Error("expected the handler not to be invoked while shutting down")
	}
	if res != nil {
		t.Errorf("expected a nil response, got %v", res)
	}

	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("expected a gRPC status error, got %T (%v)", err, err)
	}
	if st.Code() != codes.Unavailable {
		t.Errorf("expected code %s, got %s", codes.Unavailable, st.Code())
	}
	if st.Message() != "server is shutting down" {
		t.Errorf("expected message %q, got %q", "server is shutting down", st.Message())
	}
}

func TestShutdownGuard_LetsHealthChecksThroughWhileShuttingDown(t *testing.T) {
	tests := []struct {
		name   string
		method string
	}{
		{name: "check", method: healthpb.Health_Check_FullMethodName},
		{name: "list", method: healthpb.Health_List_FullMethodName},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{}
			s.shuttingDown.Store(true)

			want := "ok"
			handler := func(ctx context.Context, req any) (any, error) { return want, nil }
			info := &grpc.UnaryServerInfo{FullMethod: tt.method}

			got, err := s.shutdownGuard(context.Background(), nil, info, handler)

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != want {
				t.Errorf("expected response %v, got %v", want, got)
			}
		})
	}
}

func TestShutdownGuard_PassesThroughWhenRunning(t *testing.T) {
	s := &Server{}

	want := "ok"
	handler := func(ctx context.Context, req any) (any, error) { return want, nil }

	got, err := s.shutdownGuard(context.Background(), nil, unaryInfo(), handler)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != want {
		t.Errorf("expected response %v, got %v", want, got)
	}
}

func TestShutdownGuard_PropagatesHandlerError(t *testing.T) {
	s := &Server{}
	wantErr := status.Error(codes.NotFound, "missing")

	handler := func(ctx context.Context, req any) (any, error) { return nil, wantErr }

	_, err := s.shutdownGuard(context.Background(), nil, unaryInfo(), handler)

	if !errors.Is(err, wantErr) {
		t.Errorf("expected error %v, got %v", wantErr, err)
	}
}

func TestRecovery_TurnsPanicIntoInternal(t *testing.T) {
	tests := []struct {
		name  string
		panic any
	}{
		{name: "error value", panic: errors.New("boom")},
		{name: "string value", panic: "boom"},
		{name: "runtime error", panic: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := func(ctx context.Context, req any) (any, error) {
				if tt.panic == nil {
					var m map[string]string
					m["boom"] = "boom"
					return nil, nil
				}
				panic(tt.panic)
			}

			res, err := recovery(context.Background(), nil, unaryInfo(), handler)

			if res != nil {
				t.Errorf("expected a nil response, got %v", res)
			}

			st, ok := status.FromError(err)
			if !ok {
				t.Fatalf("expected a gRPC status error, got %T (%v)", err, err)
			}
			if st.Code() != codes.Internal {
				t.Errorf("expected code %s, got %s", codes.Internal, st.Code())
			}
			if strings.Contains(st.Message(), "boom") {
				t.Errorf("expected the panic value to stay out of the status, got %q", st.Message())
			}
		})
	}
}

func TestRecovery_PassesThroughWhenHandlerReturns(t *testing.T) {
	wantErr := status.Error(codes.NotFound, "missing")

	tests := []struct {
		name    string
		res     any
		err     error
		wantRes any
	}{
		{name: "success", res: "ok", err: nil, wantRes: "ok"},
		{name: "handler error", res: nil, err: wantErr, wantRes: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := func(ctx context.Context, req any) (any, error) { return tt.res, tt.err }

			res, err := recovery(context.Background(), nil, unaryInfo(), handler)

			if res != tt.wantRes {
				t.Errorf("expected response %v, got %v", tt.wantRes, res)
			}
			if !errors.Is(err, tt.err) {
				t.Errorf("expected error %v, got %v", tt.err, err)
			}
		})
	}
}

func unaryInfo() *grpc.UnaryServerInfo {
	return &grpc.UnaryServerInfo{FullMethod: testMethod}
}

func streamCtx(s *fakeServerTransportStream) context.Context {
	return grpc.NewContextWithServerTransportStream(context.Background(), s)
}

// assertRequestIDHeader checks that exactly one well-formed request ID was
// set on the stream, and returns it.
func assertRequestIDHeader(t *testing.T, s *fakeServerTransportStream) string {
	t.Helper()

	got := s.header.Get(requestIDHeader)
	if len(got) != 1 {
		t.Fatalf("expected exactly one %q header, got %v", requestIDHeader, got)
	}
	if len(got[0]) != reqIDLen {
		t.Errorf("expected a %d character request ID, got %q", reqIDLen, got[0])
	}
	if _, err := hex.DecodeString(got[0]); err != nil {
		t.Errorf("request ID %q is not valid hex: %v", got[0], err)
	}
	return got[0]
}

// fakeServerTransportStream stands in for the transport stream grpc.SetHeader
// reaches for in the context, so the interceptor can be exercised without a
// listener. See grpc.NewContextWithServerTransportStream.
type fakeServerTransportStream struct {
	method         string
	header         metadata.MD
	setHeaderError error
}

func (s *fakeServerTransportStream) Method() string { return s.method }

func (s *fakeServerTransportStream) SetHeader(md metadata.MD) error {
	if s.setHeaderError != nil {
		return s.setHeaderError
	}
	s.header = metadata.Join(s.header, md)
	return nil
}

func (s *fakeServerTransportStream) SendHeader(md metadata.MD) error { return s.SetHeader(md) }

func (s *fakeServerTransportStream) SetTrailer(md metadata.MD) error { return nil }
