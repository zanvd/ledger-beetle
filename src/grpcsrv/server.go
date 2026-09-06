package grpcsrv

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	"ledger-beetle/account"
	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/transfer"
)

type ServerTimeouts struct {
	// Shutdown bounds how long Run waits for in-flight RPCs to finish once
	// ctx is canceled before giving up.
	Shutdown time.Duration
}

type ServerLimits struct {
	// MaxRecvMsgSize caps request size in bytes. The Create endpoints chunk their input internally,
	// so they have no batch ceiling of their own. HTTP doesn't have the max size enforced, atm.
	MaxRecvMsgSize int
}

type Server struct {
	grpcSrv      *grpc.Server
	health       *health.Server
	logger       *slog.Logger
	address      string
	timeouts     ServerTimeouts
	limits       ServerLimits
	shuttingDown atomic.Bool
}

func NewServer(l *slog.Logger, as accountService, ts transferService, address string, timeouts ServerTimeouts, limits ServerLimits) *Server {
	s := &Server{
		logger:   l,
		address:  address,
		timeouts: timeouts,
		limits:   limits,
		health:   health.NewServer(),
	}

	s.grpcSrv = grpc.NewServer(
		grpc.MaxRecvMsgSize(limits.MaxRecvMsgSize),
		grpc.ChainUnaryInterceptor(
			reqLogger(l),
			recovery,
			s.shutdownGuard,
		),
	)

	ledgerv1.RegisterAccountServiceServer(s.grpcSrv, &accountServer{accountService: as})
	ledgerv1.RegisterTransferServiceServer(s.grpcSrv, &transferServer{transferService: ts})

	// health.NewServer seeds the overall "" status as SERVING; naming the two
	// services as well lets a prober ask about one of them on its own.
	// beginShutdown flips all three at once.
	healthpb.RegisterHealthServer(s.grpcSrv, s.health)
	s.health.SetServingStatus(ledgerv1.AccountService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	s.health.SetServingStatus(ledgerv1.TransferService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)

	// Reflection lets grpcurl / buf curl call the server without a local copy
	// of the protos. Register, rather than RegisterV1, also serves the
	// v1alpha service that older tooling still asks for.
	reflection.Register(s.grpcSrv)

	return s
}

func (s *Server) Run(ctx context.Context) error {
	lis, err := net.Listen("tcp", s.address)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", s.address, err)
	}
	return s.serve(ctx, lis)
}

// serve runs the server on an already-bound listener. Run is the entry point;
// the tests call this with a listener of their own, so they know the address
// before anything serves on it — which a configured ":0" would otherwise only
// reveal from the inside.
func (s *Server) serve(ctx context.Context, lis net.Listener) error {
	serveErr := make(chan error, 1)
	go func() {
		s.logger.InfoContext(ctx, "starting gRPC server", "port", lis.Addr().String())
		serveErr <- s.grpcSrv.Serve(lis)
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			return fmt.Errorf("gRPC server error: %w", err)
		}
	case <-ctx.Done():
		s.beginShutdown()

		s.logger.InfoContext(ctx, "shutting down gRPC server")

		stopped := make(chan struct{})
		go func() {
			s.grpcSrv.GracefulStop()
			close(stopped)
		}()

		timer := time.NewTimer(s.timeouts.Shutdown)
		defer timer.Stop()

		select {
		case <-stopped:
			s.logger.InfoContext(ctx, "gRPC server shut down")
		case <-timer.C:
			go s.grpcSrv.Stop()
			return fmt.Errorf(
				"%w: %s",
				errors.New("failed to gracefully shutdown gRPC server, force stopped it"),
				s.timeouts.Shutdown,
			)
		}
	}

	return nil
}

// beginShutdown moves the server into shutting down: shutdownGuard starts
// refusing new RPCs and the health service reports NOT_SERVING for every
// service it knows, so anything routing to this instance can take it out
// before GracefulStop begins draining. health.Server.Shutdown latches, so the
// statuses cannot be flipped back afterward.
func (s *Server) beginShutdown() {
	s.shuttingDown.Store(true)
	s.health.Shutdown()
}

type accountServer struct {
	ledgerv1.UnimplementedAccountServiceServer
	accountService accountService
}

type transferServer struct {
	ledgerv1.UnimplementedTransferServiceServer
	transferService transferService
}

type accountService interface {
	Create(context.Context, []account.Account) (account.CreateResult, error)
	List(context.Context, []*big.Int) ([]account.Account, error)
	ListBalances(context.Context, account.BalanceFilter) ([]account.Balance, error)
	Query(context.Context, account.QueryFilter) ([]account.Account, error)
}

type transferService interface {
	Create(context.Context, []transfer.Transfer) (transfer.CreateResult, error)
	List(context.Context, []*big.Int) ([]transfer.Transfer, error)
	ListByAccount(context.Context, transfer.AccountFilter) ([]transfer.Transfer, error)
	Query(context.Context, transfer.QueryFilter) ([]transfer.Transfer, error)
}
