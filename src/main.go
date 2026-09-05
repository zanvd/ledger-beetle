package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	tb "github.com/tigerbeetle/tigerbeetle-go"

	"ledger-beetle/account"
	"ledger-beetle/config"
	"ledger-beetle/event"
	"ledger-beetle/grpcsrv"
	lbHttp "ledger-beetle/http"
	"ledger-beetle/transfer"
)

const configPath = "config.yaml"

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config: %v\n", err)
		return err
	}

	logger, err := newLogger(os.Stdout, cfg.Logging)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create logger: %v\n", err)
		return err
	}
	slog.SetDefault(logger)

	logger.DebugContext(
		ctx,
		"config loaded",
		"tigerbeetle_addresses", cfg.TigerBeetle.Addresses,
		"event_driver", cfg.Event.Driver,
	)

	tbClient, err := tb.NewClient(tb.ToUint128(cfg.TigerBeetle.ClusterID), cfg.TigerBeetle.Addresses)
	if err != nil {
		logger.ErrorContext(ctx, "failed to create TigerBeetle client", "error", err)
		return fmt.Errorf("failed to create TigerBeetle client")
	}
	defer tbClient.Close()
	logger.DebugContext(ctx, "TigerBeetle client created")

	pub, closePub, err := newEventPublisher(ctx, logger, cfg.Event)
	if err != nil {
		logger.ErrorContext(ctx, "failed to create event publisher", "error", err, "driver", cfg.Event.Driver)
		return fmt.Errorf("failed to create event publisher: %w", err)
	}
	defer func() {
		if err := closePub(); err != nil {
			logger.ErrorContext(ctx, "failed to close event publisher", "error", err)
		}
	}()

	accRepo := account.NewRepository(tbClient)
	accService := account.NewService(pub, accRepo)
	txRepo := transfer.NewRepository(tbClient)
	txService := transfer.NewService(pub, txRepo)

	logger.DebugContext(ctx, "creating an HTTP server")
	httpSrv := lbHttp.NewServer(logger, accService, txService, cfg.HTTP.Address, lbHttp.ServerTimeouts{
		Shutdown:   cfg.HTTP.ShutdownTimeout.Duration(),
		ReadHeader: cfg.HTTP.ReadHeaderTimeout.Duration(),
		Read:       cfg.HTTP.ReadTimeout.Duration(),
		Write:      cfg.HTTP.WriteTimeout.Duration(),
		Idle:       cfg.HTTP.IdleTimeout.Duration(),
	})

	logger.DebugContext(ctx, "creating a gRPC server")
	grpcSrv := grpcsrv.NewServer(logger, accService, txService, cfg.GRPC.Address, grpcsrv.ServerTimeouts{
		Shutdown: cfg.GRPC.ShutdownTimeout.Duration(),
	}, grpcsrv.ServerLimits{
		MaxRecvMsgSize: cfg.GRPC.MaxRecvMsgSize,
	})

	runErrs := runServers(ctx, httpSrv.Run, grpcSrv.Run)
	if runErrs[0] != nil {
		logger.ErrorContext(ctx, "failed to run the HTTP server", "error", runErrs[0])
	}
	if runErrs[1] != nil {
		logger.ErrorContext(ctx, "failed to run the gRPC server", "error", runErrs[1])
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Event.PublishShutdownTimeout.Duration())
	defer cancel()
	closeErrs := closeServices(shutdownCtx, accService.Close, txService.Close)
	if closeErrs[0] != nil {
		logger.WarnContext(ctx, "shutting down with account publishes still in flight", "error", closeErrs[0])
	}
	if closeErrs[1] != nil {
		logger.WarnContext(ctx, "shutting down with transfer publishes still in flight", "error", closeErrs[1])
	}

	if err := errors.Join(runErrs...); err != nil {
		return fmt.Errorf("failed to run the servers: %w", err)
	}
	return nil
}

// runServers runs every server concurrently and returns their errors
// positionally. The first server to return cancels the context the others
// run under, so one exiting shuts the rest down with it.
func runServers(ctx context.Context, servers ...func(context.Context) error) []error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	errs := make([]error, len(servers))

	var wg sync.WaitGroup
	wg.Add(len(servers))
	for i, run := range servers {
		go func() {
			defer wg.Done()
			defer cancel()
			errs[i] = run(ctx)
		}()
	}
	wg.Wait()

	return errs
}

func closeServices(ctx context.Context, closers ...func(context.Context) error) []error {
	errs := make([]error, len(closers))

	var wg sync.WaitGroup
	wg.Add(len(closers))
	for i, closeFn := range closers {
		go func() {
			defer wg.Done()
			errs[i] = closeFn(ctx)
		}()
	}
	wg.Wait()

	return errs
}

var (
	errUnsupportedLogLevel  = errors.New("unsupported log level")
	errUnsupportedLogFormat = errors.New("unsupported log format")
)

func newLogger(w io.Writer, cfg config.Logging) (*slog.Logger, error) {
	var level slog.Level
	switch cfg.Level {
	case config.LogLevelDebug:
		level = slog.LevelDebug
	case config.LogLevelInfo:
		level = slog.LevelInfo
	case config.LogLevelWarn:
		level = slog.LevelWarn
	case config.LogLevelError:
		level = slog.LevelError
	default:
		return nil, fmt.Errorf("%w: %q", errUnsupportedLogLevel, cfg.Level)
	}

	opts := &slog.HandlerOptions{Level: level}
	switch cfg.Format {
	case config.LogFormatJSON:
		return slog.New(slog.NewJSONHandler(w, opts)), nil
	case config.LogFormatText:
		return slog.New(slog.NewTextHandler(w, opts)), nil
	default:
		return nil, fmt.Errorf("%w: %q", errUnsupportedLogFormat, cfg.Format)
	}
}

type eventPublisher interface {
	Publish(context.Context, string, []byte) error
}

// errUnsupportedEventDriver reports a config.EventDriver that config
// validation accepts but this package has no case for. Reaching it means the
// two have drifted, so it fails startup rather than degrading to NoOp.
var errUnsupportedEventDriver = errors.New("unsupported event driver")

// newEventPublisher constructs the configured event driver and a close
// func that shuts it down cleanly, normalizing Kafka's and RabbitMQ's
// differing Close signatures into one.
func newEventPublisher(ctx context.Context, logger *slog.Logger, cfg config.Event) (eventPublisher, func() error, error) {
	switch cfg.Driver {
	case config.EventDriverNoOp:
		logger.DebugContext(ctx, "creating no-op publisher")
		return event.NoOp{}, func() error { return nil }, nil
	case config.EventDriverKafka:
		logger.DebugContext(ctx, "creating Kafka publisher", "brokers", cfg.Kafka.Brokers)
		k, err := event.NewKafka(ctx, logger, cfg.Kafka.Brokers)
		if err != nil {
			return nil, nil, fmt.Errorf("error creating Kafka publisher: %w", err)
		}
		return k, func() error { k.Close(); return nil }, nil
	case config.EventDriverRabbitMQ:
		logger.DebugContext(ctx, "creating RabbitMQ publisher", "URL", cfg.RabbitMQ.URL)
		queues := []string{account.CreateAccDest, transfer.CreateTransferDest}
		r, err := event.NewRabbitMQ(ctx, logger, cfg.RabbitMQ.URL, queues)
		if err != nil {
			return nil, nil, fmt.Errorf("error creating RabbitMQ publisher: %w", err)
		}
		return r, r.Close, nil
	default:
		return nil, nil, fmt.Errorf("%w: %q", errUnsupportedEventDriver, cfg.Driver)
	}
}
