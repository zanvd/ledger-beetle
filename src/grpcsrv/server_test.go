package grpcsrv

import (
	"context"
	"log/slog"
	"maps"
	"math/big"
	"slices"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/transfer"
)

func TestNewServer_RegistersBothServices(t *testing.T) {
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
}

func TestServers_UnimplementedUntilHandlersLand(t *testing.T) {
	ts := &transferServer{transferService: mockTransferService{}}

	tests := []struct {
		name string
		call func(context.Context) (any, error)
	}{
		{"CreateTransfers", func(ctx context.Context) (any, error) {
			return ts.CreateTransfers(ctx, &ledgerv1.CreateTransfersRequest{})
		}},
		{"ListTransfers", func(ctx context.Context) (any, error) {
			return ts.ListTransfers(ctx, &ledgerv1.ListTransfersRequest{})
		}},
		{"ListAccountTransfers", func(ctx context.Context) (any, error) {
			return ts.ListAccountTransfers(ctx, &ledgerv1.ListAccountTransfersRequest{})
		}},
		{"QueryTransfers", func(ctx context.Context) (any, error) {
			return ts.QueryTransfers(ctx, &ledgerv1.QueryTransfersRequest{})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.call(context.Background())

			st, ok := status.FromError(err)
			if !ok {
				t.Fatalf("expected a gRPC status error, got %T (%v)", err, err)
			}
			if st.Code() != codes.Unimplemented {
				t.Errorf("expected code %s, got %s", codes.Unimplemented, st.Code())
			}
		})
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

type mockTransferService struct{}

func (mockTransferService) Create(context.Context, []transfer.Transfer) (transfer.CreateResult, error) {
	return transfer.CreateResult{}, nil
}

func (mockTransferService) List(context.Context, []*big.Int) ([]transfer.Transfer, error) {
	return nil, nil
}

func (mockTransferService) ListByAccount(context.Context, transfer.AccountFilter) ([]transfer.Transfer, error) {
	return nil, nil
}

func (mockTransferService) Query(context.Context, transfer.QueryFilter) ([]transfer.Transfer, error) {
	return nil, nil
}
