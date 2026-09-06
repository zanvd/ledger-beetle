package grpcsrv

import (
	"context"
	"log/slog"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"

	"ledger-beetle/account"
	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

// The tests in this file run the server on a real socket, which the rest of
// the package's tests deliberately do not: everything between net.Listen and
// GracefulStop — the resolved address, the interceptor chain on the wire, the
// health and reflection services, and the force stop — only exists once
// something is actually listening.

// testTimeout bounds every wait here. It is generous because it should never
// be reached: it exists to fail a wedged test loudly instead of hanging the
// whole run.
const testTimeout = 10 * time.Second

// testServer is a server running on an ephemeral loopback port, with a
// connection already dialed to it.
type testServer struct {
	*Server
	conn *grpc.ClientConn
	// addr is the resolved listening address, kept for the tests that dial it
	// again after the server has gone.
	addr string

	cancel   context.CancelFunc
	runErrCh <-chan error
	stopOnce sync.Once
	runErr   error
}

// startTestServer runs a server on 127.0.0.1:0 and dials the port it lands on,
// tearing both down when the test ends. Binding the listener here rather than
// letting Run do it is what makes the port known up front, with no waiting for
// the server to publish it.
func startTestServer(t *testing.T, as accountService, timeouts ServerTimeouts) *testServer {
	t.Helper()

	srv := NewServer(
		slog.New(slog.DiscardHandler),
		as,
		mockTransferService{},
		"127.0.0.1:0",
		timeouts,
		ServerLimits{MaxRecvMsgSize: 5 * 1024 * 1024},
	)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("error listening: %v", err)
	}
	addr := lis.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	runErrCh := make(chan error, 1)
	go func() { runErrCh <- srv.serve(ctx, lis) }()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		cancel()
		t.Fatalf("error dialing %s: %v", addr, err)
	}

	ts := &testServer{Server: srv, conn: conn, addr: addr, cancel: cancel, runErrCh: runErrCh}
	t.Cleanup(func() {
		conn.Close()
		ts.stop(t)
	})
	return ts
}

// stop cancels the server's context and waits for Run to return its error.
// The cleanup calls it for tests that never do, so it has to be repeatable —
// the error is remembered rather than read from the channel twice.
func (s *testServer) stop(t *testing.T) error {
	t.Helper()

	s.cancel()
	s.stopOnce.Do(func() {
		select {
		case s.runErr = <-s.runErrCh:
		case <-time.After(testTimeout):
			t.Fatal("timed out waiting for the server to stop")
		}
	})
	return s.runErr
}

func (s *testServer) accounts() ledgerv1.AccountServiceClient {
	return ledgerv1.NewAccountServiceClient(s.conn)
}

func (s *testServer) healthClient() healthpb.HealthClient {
	return healthpb.NewHealthClient(s.conn)
}

func TestServe_ServesRPCsOverTheWire(t *testing.T) {
	want := baseAccount(7)
	as := mockAccountService{
		listMock: func(ids []*big.Int) ([]account.Account, error) {
			if len(ids) != 1 || ids[0].Int64() != 7 {
				t.Errorf("expected the handler to receive id 7, got %v", ids)
			}
			return []account.Account{want}, nil
		},
	}

	srv := startTestServer(t, as, ServerTimeouts{Shutdown: testTimeout})

	var header metadata.MD
	res, err := srv.accounts().ListAccounts(
		t.Context(),
		&ledgerv1.ListAccountsRequest{Ids: []string{"7"}},
		grpc.Header(&header),
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(res.GetAccounts()) != 1 {
		t.Fatalf("expected 1 account, got %d", len(res.GetAccounts()))
	}
	if got := res.GetAccounts()[0].GetId(); got != "7" {
		t.Errorf("expected account id %q, got %q", "7", got)
	}

	// The interceptor chain only reaches a caller through a real transport,
	// which is what the fake-handler tests in interceptors_test.go cannot show.
	if got := header.Get(requestIDHeader); len(got) != 1 || len(got[0]) != reqIDLen {
		t.Errorf("expected one %d character %q header, got %v", reqIDLen, requestIDHeader, got)
	}
}

func TestRun_LogsTheResolvedAddress(t *testing.T) {
	logs := newCaptureHandler()

	srv := NewServer(
		slog.New(logs),
		mockAccountService{},
		mockTransferService{},
		"127.0.0.1:0",
		ServerTimeouts{Shutdown: testTimeout},
		ServerLimits{MaxRecvMsgSize: 5 * 1024 * 1024},
	)

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	// The one test that goes through Run itself, listener and all, since that
	// is the path resolving ":0" into a real port.
	go func() { runErr <- srv.Run(ctx) }()

	port := logs.waitForPort(t)
	cancel()

	select {
	case err := <-runErr:
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the server to stop")
	}

	// A configured ":0" names no port at all, so anyone reading the log to
	// find the server — an operator, a sidecar — would be none the wiser if
	// Run reported the configured address back at them.
	if port == "" || port == "0" {
		t.Errorf("expected the start log to name a resolved port, got %q", port)
	}
}

func TestServe_StopsGracefullyOnContextCancel(t *testing.T) {
	srv := startTestServer(t, mockAccountService{}, ServerTimeouts{Shutdown: testTimeout})
	addr := srv.addr

	if err := srv.stop(t); err != nil {
		t.Fatalf("expected a clean shutdown with nothing in flight, got %v", err)
	}

	// A shutdown that left the listener open would keep accepting work no
	// handler is going to serve, so prove the port is gone by dialing it anew.
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("error building a client for %s: %v", addr, err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	_, err = ledgerv1.NewAccountServiceClient(conn).ListAccounts(ctx, &ledgerv1.ListAccountsRequest{Ids: []string{"1"}})
	if err == nil {
		t.Fatal("expected the RPC to fail once the listener is closed")
	}
	if code := status.Code(err); code != codes.Unavailable && code != codes.DeadlineExceeded {
		t.Errorf("expected %s or %s, got %s (%v)", codes.Unavailable, codes.DeadlineExceeded, code, err)
	}
}

func TestServe_ForceStopsRPCsPastTheShutdownTimeout(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	// Released whatever happens, so the handler goroutine cannot outlive the
	// test even if an assertion below fails first.
	releaseHandler := sync.OnceFunc(func() { close(release) })
	defer releaseHandler()

	var once sync.Once
	as := mockAccountService{
		listMock: func([]*big.Int) ([]account.Account, error) {
			once.Do(func() { close(entered) })
			<-release
			return nil, nil
		},
	}

	srv := startTestServer(t, as, ServerTimeouts{Shutdown: 100 * time.Millisecond})

	rpcErr := make(chan error, 1)
	go func() {
		_, err := srv.accounts().ListAccounts(context.Background(), &ledgerv1.ListAccountsRequest{Ids: []string{"1"}})
		rpcErr <- err
	}()

	select {
	case <-entered:
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the RPC to reach the handler")
	}

	// The handler is wedged, so GracefulStop cannot finish and the timeout has
	// to be what ends the shutdown. Run must come back regardless: waiting on
	// a request that is never going to return would make the timeout — and
	// the process's ability to exit — worthless.
	err := srv.stop(t)
	if err == nil {
		t.Fatal("expected an error when the shutdown timeout is exceeded")
	}
	if !strings.Contains(err.Error(), "force stopped") {
		t.Errorf("expected the error to name the force stop, got %v", err)
	}

	// Run gave up without the handler having, which is exactly what "force"
	// means here — the RPC is still hanging on it.
	select {
	case err := <-rpcErr:
		t.Fatalf("expected the RPC to still be in flight behind its wedged handler, got %v", err)
	default:
	}

	releaseHandler()

	// Whether the freed RPC then completes or is cut off by the force stop is
	// a race between the two, so only the fact that it ends is asserted: an
	// RPC left hanging for good would be a leak either way.
	select {
	case <-rpcErr:
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the released RPC to end")
	}
}

func TestServe_HealthReportsNotServingWhileDraining(t *testing.T) {
	// Generous, so the graceful path is what ends this shutdown rather than
	// the timeout — the watch stream below is released before it expires.
	srv := startTestServer(t, mockAccountService{}, ServerTimeouts{Shutdown: testTimeout})

	health := srv.healthClient()

	res, err := health.Check(t.Context(), &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("unexpected error checking health: %v", err)
	}
	if res.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("expected %s while running, got %s", healthpb.HealthCheckResponse_SERVING, res.GetStatus())
	}

	watchCtx, cancelWatch := context.WithCancel(t.Context())
	defer cancelWatch()

	watch, err := health.Watch(watchCtx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("error opening a health watch: %v", err)
	}
	if got := recvStatus(t, watch); got != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("expected the watch to open on %s, got %s", healthpb.HealthCheckResponse_SERVING, got)
	}

	// Run flips the health service the moment its context goes, then blocks
	// in GracefulStop — which the open watch below keeps it doing.
	srv.cancel()

	// Streams do not pass through the unary interceptor chain, so this
	// arrives even though shutdownGuard is already refusing ordinary RPCs.
	if got := recvStatus(t, watch); got != healthpb.HealthCheckResponse_NOT_SERVING {
		t.Errorf("expected the watch to report %s once draining, got %s", healthpb.HealthCheckResponse_NOT_SERVING, got)
	}

	// The health service's Watch only ends when its own client goes away, so
	// until this cancel it is an in-flight RPC that GracefulStop waits on —
	// a prober watching health would otherwise push every shutdown onto the
	// force-stop path.
	cancelWatch()

	if err := srv.stop(t); err != nil {
		t.Errorf("expected a clean shutdown once the watch was released, got %v", err)
	}
}

func TestServe_ServesReflection(t *testing.T) {
	srv := startTestServer(t, mockAccountService{}, ServerTimeouts{Shutdown: testTimeout})

	// What grpcurl and buf curl do first: without this they have no way to
	// call the server short of a local copy of the protos.
	stream, err := reflectionpb.NewServerReflectionClient(srv.conn).ServerReflectionInfo(t.Context())
	if err != nil {
		t.Fatalf("error opening a reflection stream: %v", err)
	}

	req := &reflectionpb.ServerReflectionRequest{
		MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{},
	}
	if err := stream.Send(req); err != nil {
		t.Fatalf("error sending a reflection request: %v", err)
	}
	res, err := stream.Recv()
	if err != nil {
		t.Fatalf("error receiving a reflection response: %v", err)
	}

	var got []string
	for _, svc := range res.GetListServicesResponse().GetService() {
		got = append(got, svc.GetName())
	}
	for _, want := range []string{
		ledgerv1.AccountService_ServiceDesc.ServiceName,
		ledgerv1.TransferService_ServiceDesc.ServiceName,
		healthpb.Health_ServiceDesc.ServiceName,
	} {
		if !slices.Contains(got, want) {
			t.Errorf("expected reflection to list %s, got %v", want, got)
		}
	}
}

func TestRun_ReturnsAnErrorWhenTheAddressIsTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("error taking a port: %v", err)
	}
	defer taken.Close()

	srv := NewServer(
		slog.New(slog.DiscardHandler),
		mockAccountService{},
		mockTransferService{},
		taken.Addr().String(),
		ServerTimeouts{Shutdown: testTimeout},
		ServerLimits{MaxRecvMsgSize: 5 * 1024 * 1024},
	)

	if err := srv.Run(t.Context()); err == nil {
		t.Fatal("expected Run to fail on an address already in use")
	}
}

// captureHandler picks the port out of the server's start log line. With
// nothing on the server storing the resolved address any more, that line is
// where it surfaces, so it is what this asserts on.
type captureHandler struct {
	seen chan struct{}
	once sync.Once

	mu   sync.Mutex
	port string
}

func newCaptureHandler() *captureHandler {
	return &captureHandler{seen: make(chan struct{})}
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message != "starting gRPC server" {
		return nil
	}

	r.Attrs(func(a slog.Attr) bool {
		if a.Key != "port" {
			return true
		}
		h.mu.Lock()
		h.port = a.Value.String()
		h.mu.Unlock()
		return false
	})
	h.once.Do(func() { close(h.seen) })

	return nil
}

func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *captureHandler) WithGroup(string) slog.Handler { return h }

// waitForPort blocks until the start line has been logged and returns the port
// it named.
func (h *captureHandler) waitForPort(t *testing.T) string {
	t.Helper()

	select {
	case <-h.seen:
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the server to log that it started")
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	_, port, err := net.SplitHostPort(h.port)
	if err != nil {
		t.Fatalf("expected a host:port address in the start log, got %q: %v", h.port, err)
	}
	return port
}

func recvStatus(t *testing.T, watch grpc.ServerStreamingClient[healthpb.HealthCheckResponse]) healthpb.HealthCheckResponse_ServingStatus {
	t.Helper()

	res, err := watch.Recv()
	if err != nil {
		t.Fatalf("error receiving a health update: %v", err)
	}
	return res.GetStatus()
}
