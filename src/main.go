package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	tb "github.com/tigerbeetle/tigerbeetle-go"

	"ledger-beetle/account"
	"ledger-beetle/event"
	lbHttp "ledger-beetle/http"
	"ledger-beetle/transfer"
)

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	slog.SetDefault(logger)

	var tbAddresses []string
	if envVar := os.Getenv("TB_ADDRESSES"); envVar != "" {
		tbAddresses = strings.Split(envVar, ",")
	}
	if len(tbAddresses) == 0 {
		logger.ErrorContext(ctx, "missing TigerBeetle addresses")
		return fmt.Errorf("missing TigerBeetle addresses")
	}
	logger.DebugContext(ctx, "parsed TigerBeetle addresses", "addresses", tbAddresses)

	tbClient, err := tb.NewClient(tb.ToUint128(0), tbAddresses)
	if err != nil {
		logger.ErrorContext(ctx, "failed to create TigerBeetle client", "error", err)
		return fmt.Errorf("failed to create TigerBeetle client")
	}
	defer tbClient.Close()
	logger.DebugContext(ctx, "TigerBeetle client created")

	accRepo := account.NewRepository(tbClient)
	accService := account.NewService(event.NoOp{}, accRepo)
	txRepo := transfer.NewRepository(tbClient)
	txService := transfer.NewService(event.NoOp{}, txRepo)

	logger.DebugContext(ctx, "creating an HTTP server")
	if err := lbHttp.NewServer(logger, accService, txService).Run(ctx); err != nil {
		logger.ErrorContext(ctx, "failed to run the server", "error", err)
		return fmt.Errorf("failed to run the server: %v", err)
	}

	return nil
}
