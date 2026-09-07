// Command loadtest load-tests a running ledger-beetle server over one of its two
// transports. It warms up a pool of accounts, then hammers a weighted mix of
// the create/list/query operations either for a fixed duration or a fixed
// request count, and reports latency, throughput and error stats.
//
// The transport is a required first argument, since a deployment fronts the
// ledger with one or the other, not both: "http" drives the JSON API over
// -url, "grpc" drives the gRPC API over -addr. Everything but the request
// itself — the ID pool, the scenario mix, ramp-up, the rps cap, the stats and
// the report — is shared, so the two runs are directly comparable.
//
// The account and transfer create scenarios normally submit small, realistic
// batches. Set -account-batch-ratio / -transfer-batch-ratio (both a fraction in
// [0,1], 0 by default) to have that fraction of create calls instead submit a
// single batch larger than the 8189-event cap, exercising TigerBeetle's
// per-request chunking (see chunk.Plan). Those oversized calls are reported
// separately as "... (chunked)"; the rest stay small.
//
// Usage:
//
//	go run ./cmd/loadtest -h
//	go run ./cmd/loadtest http -h
//
//	go run ./cmd/loadtest http -url http://localhost:8080 -duration 30s -concurrency 50
//	go run ./cmd/loadtest grpc -addr localhost:9090 -duration 30s -concurrency 50
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/pprof"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// maxDataSize mirrors account.MaxDataSize/transfer.MaxDataSize: the number of
// events TigerBeetle handles in one physical batch. Duplicated here as a local
// constant rather than imported, since it is a property of the ledger the
// server talks to rather than of either wire protocol; cmd/loadtest only ever
// talks to the server over one of its published APIs. (The gRPC transport does
// import grpcsrv/gen/ledger/v1 — that generated package is the published wire
// contract itself, which is why the e2e suite imports it too, not a repository
// internal.)
const maxDataSize = 8189

const (
	transportHTTP = "http"
	transportGRPC = "grpc"
)

const (
	defaultHTTPTarget = "http://localhost:8080"
	defaultGRPCTarget = "localhost:9090"

	// maxAutoGRPCConns caps the connection count -grpc-conns picks for itself.
	// See grpcConnCount.
	maxAutoGRPCConns = 8
)

type config struct {
	target         string
	duration       time.Duration
	requests       int
	concurrency    int
	timeout        time.Duration
	seedAccounts   int
	ledger         uint
	rps            int
	rampUp         time.Duration
	jsonOut        string
	cpuProfile     string
	listIDsMax     int
	chunkBatchSize int

	wAccountCreate     int
	wAccountList       int
	wAccountQuery      int
	wAccountBalance    int
	wTransferCreate    int
	wTransferList      int
	wTransferQuery     int
	wTransferByAccount int

	accountBatchRatio  float64
	transferBatchRatio float64

	grpcConns int
}

// --- CLI -------------------------------------------------------------------

func usage(out io.Writer) {
	fmt.Fprintf(out, `Usage: loadtest <%s|%s> [flags]

Load-tests a running ledger-beetle server over one transport. A deployment
fronts the ledger with one or the other, so exactly one is named per run.

Commands:
  %-4s  drive the JSON API   (target: -url,  default %s)
  %-4s  drive the gRPC API   (target: -addr, default %s)

Run "loadtest <command> -h" for the flags a command takes.
`, transportHTTP, transportGRPC, transportHTTP, defaultHTTPTarget, transportGRPC, defaultGRPCTarget)
}

// registerCommonFlags declares every flag that means the same thing on both
// transports, which is all of them but the target and the gRPC-only knobs.
func registerCommonFlags(fs *flag.FlagSet, cfg *config) {
	fs.DurationVar(&cfg.duration, "duration", 30*time.Second, "how long to run the load phase (ignored if -requests is set)")
	fs.IntVar(&cfg.requests, "requests", 0, "total number of requests to send in the load phase (overrides -duration)")
	fs.IntVar(&cfg.concurrency, "concurrency", 50, "number of concurrent workers")
	fs.DurationVar(&cfg.timeout, "timeout", 10*time.Second, "per-request timeout")
	fs.IntVar(&cfg.seedAccounts, "seed-accounts", 20, "accounts to create during warm-up, used as debit/credit candidates for transfers")
	fs.UintVar(&cfg.ledger, "ledger", 1, "ledger ID used for created accounts/transfers")
	fs.IntVar(&cfg.rps, "rps", 0, "cap aggregate requests/sec across all workers (0 = unbounded)")
	fs.DurationVar(&cfg.rampUp, "ramp-up", 0, "spread worker start times evenly over this duration instead of launching all -concurrency workers at once (0 = instant burst)")
	fs.StringVar(&cfg.jsonOut, "json-out", "", "optional path to also write the report as JSON")
	fs.StringVar(&cfg.cpuProfile, "cpuprofile", "", "write a CPU profile of the load phase to this file (view with 'go tool pprof -http=:0 <file>')")
	fs.IntVar(&cfg.wAccountCreate, "w-account-create", 1, "relative weight of account create in the load mix")
	fs.IntVar(&cfg.wAccountList, "w-account-list", 2, "relative weight of account list in the load mix")
	fs.IntVar(&cfg.wAccountQuery, "w-account-query", 1, "relative weight of account query in the load mix")
	fs.IntVar(&cfg.wAccountBalance, "w-account-balance", 1, "relative weight of account balances in the load mix")
	fs.IntVar(&cfg.wTransferCreate, "w-transfer-create", 5, "relative weight of transfer create in the load mix")
	fs.IntVar(&cfg.wTransferList, "w-transfer-list", 2, "relative weight of transfer list in the load mix")
	fs.IntVar(&cfg.wTransferQuery, "w-transfer-query", 1, "relative weight of transfer query in the load mix")
	fs.IntVar(&cfg.wTransferByAccount, "w-transfer-by-account", 1, "relative weight of transfers-by-account in the load mix")
	fs.Float64Var(&cfg.accountBatchRatio, "account-batch-ratio", 0, "fraction (0..1) of account create calls that submit one oversized batch of -chunk-batch-size items (exercising chunk.Plan's multi-chunk path) instead of a small realistic batch; 0 disables it")
	fs.Float64Var(&cfg.transferBatchRatio, "transfer-batch-ratio", 0, "fraction (0..1) of transfer create calls that submit one oversized batch of -chunk-batch-size items (exercising chunk.Plan's multi-chunk path) instead of a single transfer; 0 disables it")
	fs.IntVar(&cfg.listIDsMax, "list-ids-max", 5, "each account or transfer list call requests a random count of IDs between 1 and this value (clamped to TigerBeetle's per-request cap)")
	// Over gRPC a large enough batch makes the response outgrow grpc-go's
	// client-side message-size limit and the call comes back
	// ResourceExhausted, which the report counts under that name.
	fs.IntVar(&cfg.chunkBatchSize, "chunk-batch-size", maxDataSize+50, "items submitted per oversized create call; only meaningful with -account-batch-ratio/-transfer-batch-ratio > 0 (a very large value can trip gRPC's client-side message-size limit)")
}

// registerGRPCFlags declares the knobs that only mean something over gRPC.
func registerGRPCFlags(fs *flag.FlagSet, cfg *config) {
	fs.IntVar(&cfg.grpcConns, "grpc-conns", 0, fmt.Sprintf("client connections to spread the workers over, round-robin by worker index (0 = auto: min(-concurrency, %d))", maxAutoGRPCConns))
}

// parseArgs reads the transport name and the flags following it. Diagnostics go
// to out rather than straight to stderr so the whole surface stays testable.
func parseArgs(args []string, out io.Writer) (string, config, error) {
	if len(args) == 0 {
		usage(out)
		return "", config{}, fmt.Errorf("missing transport: expected %q or %q as the first argument", transportHTTP, transportGRPC)
	}

	name := args[0]
	switch name {
	case transportHTTP, transportGRPC:
	case "-h", "-help", "--help", "help":
		usage(out)
		return "", config{}, flag.ErrHelp
	default:
		usage(out)
		return "", config{}, fmt.Errorf("unknown transport %q: expected %q or %q", name, transportHTTP, transportGRPC)
	}

	var cfg config
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		fmt.Fprintf(out, "Usage: loadtest %s [flags]\n\nFlags:\n", name)
		fs.PrintDefaults()
	}

	switch name {
	case transportHTTP:
		fs.StringVar(&cfg.target, "url", defaultHTTPTarget, "base URL of the ledger-beetle HTTP server")
	case transportGRPC:
		fs.StringVar(&cfg.target, "addr", defaultGRPCTarget, "address of the ledger-beetle gRPC server")
	}
	registerCommonFlags(fs, &cfg)
	if name == transportGRPC {
		registerGRPCFlags(fs, &cfg)
	}

	if err := fs.Parse(args[1:]); err != nil {
		return "", config{}, err
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return "", config{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if name == transportHTTP {
		cfg.target = strings.TrimRight(cfg.target, "/")
	}
	if err := cfg.validate(out); err != nil {
		return "", config{}, err
	}

	return name, cfg, nil
}

// validate rejects the settings that cannot work at all and warns about the
// ones that merely won't measure what the caller probably meant.
func (cfg *config) validate(out io.Writer) error {
	if cfg.concurrency < 1 {
		return fmt.Errorf("-concurrency must be >= 1")
	}
	if cfg.rampUp > 0 && cfg.requests <= 0 && cfg.rampUp >= cfg.duration {
		fmt.Fprintf(out, "warning: -ramp-up (%s) >= -duration (%s); most workers will get little or no time at full concurrency\n", cfg.rampUp, cfg.duration)
	}
	if cfg.listIDsMax < 1 {
		return fmt.Errorf("-list-ids-max must be >= 1")
	}
	if cfg.listIDsMax > maxDataSize {
		fmt.Fprintf(out, "warning: -list-ids-max (%d) exceeds TigerBeetle's per-request cap (%d); clamping\n", cfg.listIDsMax, maxDataSize)
		cfg.listIDsMax = maxDataSize
	}
	if cfg.accountBatchRatio < 0 || cfg.accountBatchRatio > 1 {
		return fmt.Errorf("-account-batch-ratio must be between 0 and 1")
	}
	if cfg.transferBatchRatio < 0 || cfg.transferBatchRatio > 1 {
		return fmt.Errorf("-transfer-batch-ratio must be between 0 and 1")
	}
	if (cfg.accountBatchRatio > 0 || cfg.transferBatchRatio > 0) && cfg.chunkBatchSize <= maxDataSize {
		fmt.Fprintf(out, "warning: -chunk-batch-size (%d) does not exceed the per-request cap (%d); the oversized create calls won't actually exercise chunk.Plan's multi-chunk path\n", cfg.chunkBatchSize, maxDataSize)
	}
	if cfg.grpcConns < 0 {
		return fmt.Errorf("-grpc-conns must be >= 0")
	}
	return nil
}

// newTransport builds the transport the named command drives.
func newTransport(name string, cfg config) (transport, error) {
	switch name {
	case transportHTTP:
		return newHTTPTransport(cfg), nil
	case transportGRPC:
		return newGRPCTransport(cfg)
	default:
		return nil, fmt.Errorf("unknown transport %q", name)
	}
}

// --- orchestration ---------------------------------------------------------

func run() error {
	name, cfg, err := parseArgs(os.Args[1:], os.Stderr)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	t, err := newTransport(name, cfg)
	if err != nil {
		return err
	}
	defer t.close()

	pool := newPool()

	fmt.Printf("Warming up: seeding %d accounts against %s over %s ...\n", cfg.seedAccounts, cfg.target, name)
	seedResults, seedElapsed := seed(ctx, t, cfg, pool)
	seedStats := summarize(seedResults, seedElapsed, t.classifyErr)
	if seedStats.Completed == 0 {
		return fmt.Errorf("warm-up failed: 0/%d account creation requests succeeded, is the server up at %s?", seedStats.Total, cfg.target)
	}
	printReport("Warm-up (account seeding)", seedStats, false)

	if pool.accountLen() < 2 {
		return fmt.Errorf("warm-up only produced %d account(s); need at least 2 for transfers", pool.accountLen())
	}

	fmt.Println()
	rampLabel := "instant"
	if cfg.rampUp > 0 {
		rampLabel = cfg.rampUp.String()
	}
	if cfg.requests > 0 {
		fmt.Printf("Load test: %d requests, %d workers (ramp-up %s), rps cap %s ...\n", cfg.requests, cfg.concurrency, rampLabel, rpsLabel(cfg.rps))
	} else {
		fmt.Printf("Load test: %s, %d workers (ramp-up %s), rps cap %s ...\n", cfg.duration, cfg.concurrency, rampLabel, rpsLabel(cfg.rps))
	}

	if cfg.cpuProfile != "" {
		f, err := os.Create(cfg.cpuProfile)
		if err != nil {
			return fmt.Errorf("creating cpu profile: %w", err)
		}
		defer f.Close()
		if err := pprof.StartCPUProfile(f); err != nil {
			return fmt.Errorf("starting cpu profile: %w", err)
		}
		defer pprof.StopCPUProfile()
	}

	loadResults, elapsed := loadTest(ctx, t, cfg, pool)

	if cfg.cpuProfile != "" {
		pprof.StopCPUProfile()
		fmt.Printf("\nCPU profile written to %s (inspect with: go tool pprof -http=:0 %s)\n", cfg.cpuProfile, cfg.cpuProfile)
	}

	stats := summarize(loadResults, elapsed, t.classifyErr)

	fmt.Println()
	printReport("Load test — overall", stats, true)
	for o := op(0); o < numOps; o++ {
		endpoint := t.label(o)
		var subset []result
		for _, r := range loadResults {
			if r.endpoint == endpoint {
				subset = append(subset, r)
			}
		}
		if len(subset) == 0 {
			continue
		}
		s := summarize(subset, elapsed, t.classifyErr)
		fmt.Println()
		printReport("Load test — "+endpoint, s, false)
	}

	if cfg.jsonOut != "" {
		if err := writeJSONReport(cfg.jsonOut, name, seedStats, stats); err != nil {
			return fmt.Errorf("writing json report: %w", err)
		}
		fmt.Printf("\nJSON report written to %s\n", cfg.jsonOut)
	}

	return nil
}

func rpsLabel(rps int) string {
	if rps <= 0 {
		return "none"
	}
	return strconv.Itoa(rps)
}
