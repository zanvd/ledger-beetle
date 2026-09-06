package grpcsrv

import (
	"log/slog"
	"maps"
	"slices"
	"testing"
	"time"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

func TestNewServer_RegistersServices(t *testing.T) {
	srv := newTestServer()

	// Registration is written once, here, so the handler tasks never have
	// to touch server.go. If an RPC is added to a proto and not to this
	// list, the service is registered without it and nothing else notices.
	want := map[string][]string{
		"ledger.v1.AccountService": {
			"CreateAccounts",
			"ListAccounts",
			"ListAccountBalances",
			"QueryAccounts",
		},
		"ledger.v1.TransferService": {
			"CreateTransfers",
			"ListTransfers",
			"ListAccountTransfers",
			"QueryTransfers",
		},
	}

	info := srv.grpcSrv.GetServiceInfo()

	for _, service := range []string{
		"grpc.health.v1.Health",
		"grpc.reflection.v1.ServerReflection",
		"grpc.reflection.v1alpha.ServerReflection",
	} {
		if _, ok := info[service]; !ok {
			t.Errorf("expected %s to be registered, registered services: %v", service, slices.Sorted(maps.Keys(info)))
		}
	}

	for service, wantMethods := range want {
		got, ok := info[service]
		if !ok {
			t.Errorf("expected %s to be registered, registered services: %v", service, slices.Sorted(maps.Keys(info)))
			continue
		}

		gotMethods := make([]string, 0, len(got.Methods))
		for _, m := range got.Methods {
			gotMethods = append(gotMethods, m.Name)
		}
		slices.Sort(gotMethods)
		slices.Sort(wantMethods)

		if !slices.Equal(gotMethods, wantMethods) {
			t.Errorf("expected %s to expose %v, got %v", service, wantMethods, gotMethods)
		}
	}
}

func TestNewServer_WiresFields(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	timeouts := ServerTimeouts{Shutdown: 5 * time.Second}
	limits := ServerLimits{MaxRecvMsgSize: 5 * 1024 * 1024}

	srv := NewServer(logger, mockAccountService{}, mockTransferService{}, ":9090", timeouts, limits)

	if srv.grpcSrv == nil {
		t.Error("expected a gRPC server to be built")
	}
	if srv.logger != logger {
		t.Error("expected the given logger to be kept")
	}
	if srv.address != ":9090" {
		t.Errorf("expected address %q, got %q", ":9090", srv.address)
	}
	if srv.timeouts != timeouts {
		t.Errorf("expected timeouts %+v, got %+v", timeouts, srv.timeouts)
	}
	if srv.limits != limits {
		t.Errorf("expected limits %+v, got %+v", limits, srv.limits)
	}
	if srv.shuttingDown.Load() {
		t.Error("expected a fresh server not to be shutting down")
	}
	if srv.health == nil {
		t.Error("expected a health server to be built")
	}
}

func TestNewServer_HealthStartsServing(t *testing.T) {
	srv := newTestServer()

	for _, service := range []string{
		"",
		ledgerv1.AccountService_ServiceDesc.ServiceName,
		ledgerv1.TransferService_ServiceDesc.ServiceName,
	} {
		res, err := srv.health.Check(t.Context(), &healthpb.HealthCheckRequest{Service: service})
		if err != nil {
			t.Fatalf("unexpected error checking %q: %v", service, err)
		}
		if res.GetStatus() != healthpb.HealthCheckResponse_SERVING {
			t.Errorf("expected %q to be %s, got %s", service, healthpb.HealthCheckResponse_SERVING, res.GetStatus())
		}
	}
}

func TestBeginShutdown_GuardsRPCsAndReportsNotServing(t *testing.T) {
	srv := newTestServer()

	srv.beginShutdown()

	if !srv.shuttingDown.Load() {
		t.Error("expected the server to be marked as shutting down")
	}

	for _, service := range []string{
		"",
		ledgerv1.AccountService_ServiceDesc.ServiceName,
		ledgerv1.TransferService_ServiceDesc.ServiceName,
	} {
		res, err := srv.health.Check(t.Context(), &healthpb.HealthCheckRequest{Service: service})
		if err != nil {
			t.Fatalf("unexpected error checking %q: %v", service, err)
		}
		if res.GetStatus() != healthpb.HealthCheckResponse_NOT_SERVING {
			t.Errorf("expected %q to be %s, got %s", service, healthpb.HealthCheckResponse_NOT_SERVING, res.GetStatus())
		}
	}
}

func newTestServer() *Server {
	return NewServer(
		slog.New(slog.DiscardHandler),
		mockAccountService{},
		mockTransferService{},
		"127.0.0.1:0",
		ServerTimeouts{Shutdown: time.Second},
		ServerLimits{MaxRecvMsgSize: 5 * 1024 * 1024},
	)
}
