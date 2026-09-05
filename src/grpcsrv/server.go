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

	return s
}

func (s *Server) Run(ctx context.Context) error {
	lis, err := net.Listen("tcp", s.address)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", s.address, err)
	}

	serveErr := make(chan error, 1)
	go func() {
		s.logger.InfoContext(ctx, "starting gRPC server", "port", s.address)
		serveErr <- s.grpcSrv.Serve(lis)
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			return fmt.Errorf("gRPC server error: %w", err)
		}
	case <-ctx.Done():
		s.shuttingDown.Store(true)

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
			s.grpcSrv.Stop()
			<-stopped
			return fmt.Errorf(
				"%w: %s",
				errors.New("failed to gracefully shutdown gRPC server, force stopped it"),
				s.timeouts.Shutdown,
			)
		}
	}

	return nil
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
