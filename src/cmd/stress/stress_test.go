package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

// --- CLI -------------------------------------------------------------------

func TestParseArgsTransport(t *testing.T) {
	t.Run("a missing transport is refused", func(t *testing.T) {
		_, _, err := parseArgs(nil, io.Discard)
		if err == nil {
			t.Fatal("expected an error for no arguments, got none")
		}
		if !strings.Contains(err.Error(), "missing transport") {
			t.Errorf("got error %q, want it to mention the missing transport", err)
		}
	})

	t.Run("an unknown transport is refused", func(t *testing.T) {
		_, _, err := parseArgs([]string{"thrift"}, io.Discard)
		if err == nil {
			t.Fatal("expected an error for an unknown transport, got none")
		}
		if !strings.Contains(err.Error(), `"thrift"`) {
			t.Errorf("got error %q, want it to name the unknown transport", err)
		}
	})

	t.Run("-h asks for help rather than failing", func(t *testing.T) {
		_, _, err := parseArgs([]string{"-h"}, io.Discard)
		if !errors.Is(err, flag.ErrHelp) {
			t.Errorf("got error %v, want flag.ErrHelp", err)
		}
	})

	t.Run("a stray positional argument is refused", func(t *testing.T) {
		_, _, err := parseArgs([]string{"http", "localhost:8080"}, io.Discard)
		if err == nil {
			t.Fatal("expected an error for a stray argument, got none")
		}
	})
}

func TestParseArgsTargets(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantName   string
		wantTarget string
	}{
		{"http defaults to the local HTTP server", []string{"http"}, transportHTTP, defaultHTTPTarget},
		{"grpc defaults to the local gRPC server", []string{"grpc"}, transportGRPC, defaultGRPCTarget},
		{"http takes -url", []string{"http", "-url", "http://example:9000"}, transportHTTP, "http://example:9000"},
		{"http trims a trailing slash", []string{"http", "-url", "http://example:9000/"}, transportHTTP, "http://example:9000"},
		{"grpc takes -addr", []string{"grpc", "-addr", "example:9090"}, transportGRPC, "example:9090"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, cfg, err := parseArgs(tt.args, io.Discard)
			if err != nil {
				t.Fatalf("error parsing %v: %v", tt.args, err)
			}
			if name != tt.wantName {
				t.Errorf("got transport %q, want %q", name, tt.wantName)
			}
			if cfg.target != tt.wantTarget {
				t.Errorf("got target %q, want %q", cfg.target, tt.wantTarget)
			}
		})
	}
}

func TestParseArgsFlagScoping(t *testing.T) {
	t.Run("the gRPC knobs are rejected on http", func(t *testing.T) {
		if _, _, err := parseArgs([]string{"http", "-grpc-conns", "4"}, io.Discard); err == nil {
			t.Fatal("expected -grpc-conns to be unknown on the http command, got no error")
		}
	})

	t.Run("-addr is rejected on http", func(t *testing.T) {
		if _, _, err := parseArgs([]string{"http", "-addr", "x:1"}, io.Discard); err == nil {
			t.Fatal("expected -addr to be unknown on the http command, got no error")
		}
	})

	t.Run("-url is rejected on grpc", func(t *testing.T) {
		if _, _, err := parseArgs([]string{"grpc", "-url", "http://x"}, io.Discard); err == nil {
			t.Fatal("expected -url to be unknown on the grpc command, got no error")
		}
	})

	t.Run("the connection count defaults to auto", func(t *testing.T) {
		_, cfg, err := parseArgs([]string{"grpc"}, io.Discard)
		if err != nil {
			t.Fatalf("error parsing: %v", err)
		}
		if cfg.grpcConns != 0 {
			t.Errorf("got -grpc-conns %d, want 0 (auto)", cfg.grpcConns)
		}
	})

	t.Run("the common flags reach both commands", func(t *testing.T) {
		for _, name := range []string{transportHTTP, transportGRPC} {
			_, cfg, err := parseArgs([]string{name, "-concurrency", "7", "-requests", "9"}, io.Discard)
			if err != nil {
				t.Fatalf("error parsing for %s: %v", name, err)
			}
			if cfg.concurrency != 7 || cfg.requests != 9 {
				t.Errorf("%s: got concurrency=%d requests=%d, want 7 and 9", name, cfg.concurrency, cfg.requests)
			}
		}
	})
}

func TestParseArgsValidation(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"zero concurrency", []string{"http", "-concurrency", "0"}},
		{"zero list-ids-max", []string{"http", "-list-ids-max", "0"}},
		{"account batch ratio above one", []string{"http", "-account-batch-ratio", "1.5"}},
		{"transfer batch ratio below zero", []string{"http", "-transfer-batch-ratio", "-0.5"}},
		{"negative grpc conns", []string{"grpc", "-grpc-conns", "-1"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := parseArgs(tt.args, io.Discard); err == nil {
				t.Fatalf("expected %v to be refused, got no error", tt.args)
			}
		})
	}
}

func TestParseArgsClampsListIDsMax(t *testing.T) {
	var out strings.Builder
	_, cfg, err := parseArgs([]string{"http", "-list-ids-max", "100000"}, &out)
	if err != nil {
		t.Fatalf("error parsing: %v", err)
	}
	if cfg.listIDsMax != maxDataSize {
		t.Errorf("got -list-ids-max %d, want it clamped to %d", cfg.listIDsMax, maxDataSize)
	}
	if !strings.Contains(out.String(), "clamping") {
		t.Errorf("got output %q, want a clamping warning", out.String())
	}
}

// --- connection pool sizing -------------------------------------------------

func TestGRPCConnCount(t *testing.T) {
	tests := []struct {
		name        string
		conns       int
		concurrency int
		want        int
	}{
		{"an explicit count wins", 3, 500, 3},
		{"auto caps at the ceiling", 0, 500, maxAutoGRPCConns},
		{"auto never exceeds the worker count", 0, 2, 2},
		{"auto is at least one", 0, 1, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := grpcConnCount(config{grpcConns: tt.conns, concurrency: tt.concurrency})
			if got != tt.want {
				t.Errorf("got %d connections, want %d", got, tt.want)
			}
		})
	}
}

// --- pool -------------------------------------------------------------------

func TestSampleDistinct(t *testing.T) {
	src := []string{"a", "b", "c", "d", "e"}

	t.Run("picks n distinct elements", func(t *testing.T) {
		got := sampleDistinct(src, 3)
		if len(got) != 3 {
			t.Fatalf("got %d elements, want 3", len(got))
		}
		seen := map[string]bool{}
		for _, s := range got {
			if seen[s] {
				t.Errorf("element %q sampled twice: %v", s, got)
			}
			seen[s] = true
		}
	})

	t.Run("asking for more than there is returns everything", func(t *testing.T) {
		if got := sampleDistinct(src, 99); len(got) != len(src) {
			t.Errorf("got %d elements, want %d", len(got), len(src))
		}
	})

	t.Run("an empty source yields nothing", func(t *testing.T) {
		if got := sampleDistinct(nil, 3); got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})

	t.Run("asking for none yields nothing", func(t *testing.T) {
		if got := sampleDistinct(src, 0); got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})
}

// --- stats ------------------------------------------------------------------

func TestPercentile(t *testing.T) {
	sorted := make([]time.Duration, 100)
	for i := range sorted {
		sorted[i] = time.Duration(i+1) * time.Millisecond
	}

	tests := []struct {
		p    int
		want time.Duration
	}{
		{50, 50 * time.Millisecond},
		{90, 90 * time.Millisecond},
		{99, 99 * time.Millisecond},
		{100, 100 * time.Millisecond},
	}
	for _, tt := range tests {
		if got := percentile(sorted, tt.p); got != tt.want {
			t.Errorf("p%d: got %s, want %s", tt.p, got, tt.want)
		}
	}

	if got := percentile(nil, 50); got != 0 {
		t.Errorf("got %s for an empty set, want 0", got)
	}
}

func TestSummarize(t *testing.T) {
	results := []result{
		{endpoint: "a", latency: 10 * time.Millisecond, success: true, bizFailed: 2},
		{endpoint: "a", latency: 20 * time.Millisecond, success: true},
		{endpoint: "a", latency: 30 * time.Millisecond, status: 500},
		{endpoint: "a", latency: 40 * time.Millisecond, err: errors.New("boom")},
		{endpoint: "a", skipped: true},
	}

	s := summarize(results, 2*time.Second, func(error) string { return "bucket" })

	if s.Total != 5 {
		t.Errorf("got total %d, want 5", s.Total)
	}
	if s.Completed != 2 {
		t.Errorf("got completed %d, want 2", s.Completed)
	}
	if s.Failed != 2 {
		t.Errorf("got failed %d, want 2", s.Failed)
	}
	if s.Skipped != 1 {
		t.Errorf("got skipped %d, want 1", s.Skipped)
	}
	if s.BizFailed != 2 {
		t.Errorf("got business failures %d, want 2", s.BizFailed)
	}
	if s.SuccessRate != 50 {
		t.Errorf("got success rate %.2f, want 50", s.SuccessRate)
	}
	if s.RPS != 2 {
		t.Errorf("got %.2f req/s, want 2 (4 measured over 2s)", s.RPS)
	}
	if s.MinLatency != 10*time.Millisecond || s.MaxLatency != 40*time.Millisecond {
		t.Errorf("got latency range %s..%s, want 10ms..40ms", s.MinLatency, s.MaxLatency)
	}
	if s.StatusCodes["500"] != 1 {
		t.Errorf("got status codes %v, want one 500", s.StatusCodes)
	}
	if s.ErrorsByMsg["bucket"] != 1 {
		t.Errorf("got errors %v, want one classified as \"bucket\"", s.ErrorsByMsg)
	}
}

func TestSummarizeEmpty(t *testing.T) {
	s := summarize(nil, time.Second, classifyErrMsg)
	if s.Total != 0 || s.SuccessRate != 0 || s.AvgLatency != 0 {
		t.Errorf("got %+v, want a zeroed summary", s)
	}
}

func TestFormatCounts(t *testing.T) {
	got := formatCounts(map[string]int{"timeout": 2, "canceled": 1, "unavailable": 3})
	want := "canceled=1, timeout=2, unavailable=3"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := formatCounts(nil); got != "" {
		t.Errorf("got %q for an empty map, want an empty string", got)
	}
}

// --- error classification ---------------------------------------------------

func TestClassifyErrMsg(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{errors.New("context deadline exceeded"), "timeout"},
		{errors.New("dial tcp: i/o timeout"), "timeout"},
		{errors.New("dial tcp 127.0.0.1:8080: connect: connection refused"), "connection_refused"},
		{errors.New("unexpected EOF"), "connection_closed"},
		{errors.New("something else"), "other: something else"},
	}
	for _, tt := range tests {
		if got := classifyErrMsg(tt.err); got != tt.want {
			t.Errorf("classifyErrMsg(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestGRPCClassifyErr(t *testing.T) {
	var tr grpcTransport

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"deadline shares the HTTP timeout bucket", status.Error(codes.DeadlineExceeded, "too slow"), "timeout"},
		{"unavailable", status.Error(codes.Unavailable, "no backend"), "unavailable"},
		{"canceled", status.Error(codes.Canceled, "gone"), "canceled"},
		{"resource exhausted", status.Error(codes.ResourceExhausted, "too big"), "resource_exhausted"},
		{"invalid argument is snake-cased", status.Error(codes.InvalidArgument, "bad"), "invalid_argument"},
		{"internal", status.Error(codes.Internal, "oops"), "internal"},
		{"unimplemented", status.Error(codes.Unimplemented, "nope"), "unimplemented"},
		{"a plain error falls back to the message", errors.New("connection refused"), "connection_refused"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tr.classifyErr(tt.err); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSnakeCase(t *testing.T) {
	tests := map[string]string{
		"InvalidArgument":    "invalid_argument",
		"Internal":           "internal",
		"FailedPrecondition": "failed_precondition",
		"":                   "",
	}
	for in, want := range tests {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

// --- labels -----------------------------------------------------------------

func TestLabelsAreCompleteAndDistinct(t *testing.T) {
	for _, tt := range []struct {
		name   string
		labels [numOps]string
	}{
		{"http", httpLabels},
		{"grpc", grpcLabels},
	} {
		t.Run(tt.name, func(t *testing.T) {
			seen := map[string]bool{}
			for o := op(0); o < numOps; o++ {
				label := tt.labels[o]
				if label == "" {
					t.Errorf("operation %d has no label", o)
				}
				if seen[label] {
					t.Errorf("label %q is used for more than one operation", label)
				}
				seen[label] = true
			}
		})
	}
}

// --- the load phase ---------------------------------------------------------

// fakeTransport answers every call immediately, minting IDs so the pool grows
// the way a live run's would. It stands in for a server so the load loop's own
// behaviour — request accounting, worker fan-out, the pool feedback — can be
// tested without one.
type fakeTransport struct {
	mu    sync.Mutex
	calls int
	next  int

	workers map[int]bool
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{workers: map[int]bool{}}
}

func (f *fakeTransport) label(o op) string { return httpLabels[o] }

func (f *fakeTransport) classifyErr(err error) string { return classifyErrMsg(err) }

func (f *fakeTransport) forWorker(i int) caller {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workers[i] = true
	return f
}

func (f *fakeTransport) close() error { return nil }

func (f *fakeTransport) ok() result {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return result{latency: time.Millisecond, status: 200, success: true}
}

func (f *fakeTransport) mint(n int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, n)
	for i := range ids {
		f.next++
		ids[i] = fmt.Sprintf("%d", f.next)
	}
	f.calls++
	return ids
}

func (f *fakeTransport) createAccounts(_ context.Context, specs []accountSpec) ([]string, result) {
	return f.mint(len(specs)), result{latency: time.Millisecond, status: 201, success: true}
}

func (f *fakeTransport) createTransfers(_ context.Context, specs []transferSpec) ([]string, result) {
	return f.mint(len(specs)), result{latency: time.Millisecond, status: 201, success: true}
}

func (f *fakeTransport) listAccounts(context.Context, []string) result     { return f.ok() }
func (f *fakeTransport) queryAccounts(context.Context) result              { return f.ok() }
func (f *fakeTransport) accountBalances(context.Context, string) result    { return f.ok() }
func (f *fakeTransport) listTransfers(context.Context, []string) result    { return f.ok() }
func (f *fakeTransport) queryTransfers(context.Context) result             { return f.ok() }
func (f *fakeTransport) transfersByAccount(context.Context, string) result { return f.ok() }

func testConfig() config {
	return config{
		concurrency:        4,
		requests:           200,
		timeout:            time.Second,
		seedAccounts:       4,
		ledger:             1,
		listIDsMax:         5,
		chunkBatchSize:     maxDataSize + 50,
		wAccountCreate:     1,
		wAccountList:       2,
		wAccountQuery:      1,
		wAccountBalance:    1,
		wTransferCreate:    5,
		wTransferList:      2,
		wTransferQuery:     1,
		wTransferByAccount: 1,
	}
}

func TestSeedFillsThePool(t *testing.T) {
	cfg := testConfig()
	f := newFakeTransport()
	p := newPool()

	results, _ := seed(context.Background(), f, cfg, p)
	if len(results) == 0 {
		t.Fatal("got no warm-up results, want at least one")
	}
	if p.accountLen() < cfg.seedAccounts {
		t.Errorf("got %d seeded accounts, want at least %d", p.accountLen(), cfg.seedAccounts)
	}
}

func TestLoadTestRunsExactlyTheRequestedCount(t *testing.T) {
	cfg := testConfig()
	f := newFakeTransport()
	p := newPool()
	p.addAccounts([]string{"1", "2", "3"})

	results, elapsed := loadTest(context.Background(), f, cfg, p)

	if len(results) != cfg.requests {
		t.Errorf("got %d results, want %d", len(results), cfg.requests)
	}
	if elapsed <= 0 {
		t.Errorf("got elapsed %s, want a positive duration", elapsed)
	}
	if p.transferLen() == 0 {
		t.Error("got no transfers in the pool, want the created IDs fed back into it")
	}
	if p.accountLen() <= 3 {
		t.Errorf("got %d accounts in the pool, want more than the 3 seeded", p.accountLen())
	}

	f.mu.Lock()
	workers := len(f.workers)
	f.mu.Unlock()
	if workers != cfg.concurrency {
		t.Errorf("got %d workers asking for a caller, want %d", workers, cfg.concurrency)
	}

	for _, r := range results {
		if r.endpoint == "" {
			t.Fatalf("got a result with no endpoint label: %+v", r)
		}
	}
}

func TestLoadTestStopsOnCancel(t *testing.T) {
	cfg := testConfig()
	cfg.requests = 0
	cfg.duration = time.Hour

	f := newFakeTransport()
	p := newPool()
	p.addAccounts([]string{"1", "2"})

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		loadTest(ctx, f, cfg, p)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("loadTest did not stop when its context was cancelled")
	}
}

// --- scenarios --------------------------------------------------------------

func TestScenariosSkipWhenThePoolIsEmpty(t *testing.T) {
	cfg := testConfig()
	f := newFakeTransport()
	p := newPool()

	tests := []struct {
		name string
		fn   scenarioFunc
		op   op
	}{
		{"account list", scenarioAccountList, opAccountList},
		{"account balances", scenarioAccountBalance, opAccountBalance},
		{"transfer list", scenarioTransferList, opTransferList},
		{"transfers by account", scenarioTransferByAccount, opTransferByAccount},
		{"transfer create", scenarioTransferCreate, opTransferCreate},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.fn(context.Background(), f, cfg, p)
			if !r.skipped {
				t.Errorf("got %+v, want a skipped result", r)
			}
			if r.endpoint != f.label(tt.op) {
				t.Errorf("got endpoint %q, want %q", r.endpoint, f.label(tt.op))
			}
		})
	}
}

func TestPickScenarioHonoursWeights(t *testing.T) {
	marker := func(id int) scenarioFunc {
		return func(context.Context, caller, config, *pool) result {
			return result{status: id}
		}
	}
	mix := []weightedScenario{
		{marker(1), 3},
		{marker(2), 0},
		{marker(3), 1},
	}

	counts := map[int]int{}
	for i := 0; i < 4000; i++ {
		counts[pickScenario(mix, 4)(context.Background(), nil, config{}, nil).status]++
	}

	if counts[2] != 0 {
		t.Errorf("a zero-weight scenario was picked %d times", counts[2])
	}
	if counts[1] == 0 || counts[3] == 0 {
		t.Fatalf("got counts %v, want every weighted scenario to be reachable", counts)
	}
	if counts[1] <= counts[3] {
		t.Errorf("got counts %v, want the weight-3 scenario picked more often than the weight-1 one", counts)
	}
}

func TestBuildMixCoversEveryWeight(t *testing.T) {
	cfg := testConfig()
	mix := buildMix(cfg)
	if len(mix) != 8 {
		t.Fatalf("got %d scenarios in the mix, want 8", len(mix))
	}
	total := 0
	for _, s := range mix {
		total += s.weight
	}
	want := cfg.wAccountCreate + cfg.wAccountList + cfg.wAccountQuery + cfg.wAccountBalance +
		cfg.wTransferCreate + cfg.wTransferList + cfg.wTransferQuery + cfg.wTransferByAccount
	if total != want {
		t.Errorf("got total weight %d, want %d", total, want)
	}
}

// --- the gRPC client path ---------------------------------------------------

// TestGRPCTransportCallsTheServer drives every operation against a bare gRPC
// server with no services registered, so each call reaches the wire and comes
// back Unimplemented. That is enough to check the parts that don't need a
// ledger behind them: the dial, the connection pool, the request each
// operation builds, and the classification of what comes back.
func TestGRPCTransportCallsTheServer(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("error listening: %v", err)
	}
	srv := grpc.NewServer()
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	cfg := testConfig()
	cfg.target = lis.Addr().String()
	cfg.grpcConns = 3

	tr, err := newGRPCTransport(cfg)
	if err != nil {
		t.Fatalf("error building the gRPC transport: %v", err)
	}
	t.Cleanup(func() { _ = tr.close() })

	if len(tr.callers) != 3 {
		t.Fatalf("got %d connections, want 3", len(tr.callers))
	}
	for i, want := range []*grpcCaller{tr.callers[0], tr.callers[1], tr.callers[2], tr.callers[0]} {
		if got := tr.forWorker(i); got != caller(want) {
			t.Errorf("worker %d got connection %v, want %v (round-robin)", i, got, want)
		}
	}

	ctx := context.Background()
	calls := map[string]func() result{
		"CreateAccounts":      func() result { _, r := tr.createAccounts(ctx, []accountSpec{{code: 1}}); return r },
		"ListAccounts":        func() result { return tr.listAccounts(ctx, []string{"1", "2"}) },
		"QueryAccounts":       func() result { return tr.queryAccounts(ctx) },
		"ListAccountBalances": func() result { return tr.accountBalances(ctx, "1") },
		"CreateTransfers": func() result {
			_, r := tr.createTransfers(ctx, []transferSpec{{debit: "1", credit: "2", amount: "5"}})
			return r
		},
		"ListTransfers":        func() result { return tr.listTransfers(ctx, []string{"1"}) },
		"QueryTransfers":       func() result { return tr.queryTransfers(ctx) },
		"ListAccountTransfers": func() result { return tr.transfersByAccount(ctx, "1") },
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			r := call()
			if r.success {
				t.Fatal("got a successful call against a server with no services registered")
			}
			if r.latency <= 0 {
				t.Errorf("got latency %s, want the call to be timed", r.latency)
			}
			if got := tr.classifyErr(r.err); got != "unimplemented" {
				t.Errorf("got error bucket %q (%v), want \"unimplemented\"", got, r.err)
			}
		})
	}
}

// TestGRPCTransportTimesOut checks the per-request timeout lands on the
// context, which is where gRPC needs it — http.Client.Timeout has no
// equivalent here.
func TestGRPCTransportTimesOut(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("error listening: %v", err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	// Nothing ever accepts on this listener's backlog beyond the TCP
	// handshake, so the HTTP/2 preface never completes and the call sits
	// until its deadline.

	cfg := testConfig()
	cfg.target = lis.Addr().String()
	cfg.grpcConns = 1
	cfg.timeout = 100 * time.Millisecond

	tr, err := newGRPCTransport(cfg)
	if err != nil {
		t.Fatalf("error building the gRPC transport: %v", err)
	}
	t.Cleanup(func() { _ = tr.close() })

	r := tr.queryAccounts(context.Background())
	if r.success {
		t.Fatal("got a successful call against a listener that never serves gRPC")
	}
	if got := tr.classifyErr(r.err); got != "timeout" {
		t.Errorf("got error bucket %q (%v), want \"timeout\"", got, r.err)
	}
}

// --- oversized (chunked) creates over gRPC ----------------------------------

// stubLedger is a gRPC server that accepts creates and echoes back one created
// row per submitted item, so a test can see exactly how many items a create
// call actually put on the wire.
type stubLedger struct {
	ledgerv1.UnimplementedAccountServiceServer
	ledgerv1.UnimplementedTransferServiceServer

	mu            sync.Mutex
	accountsSeen  []int
	transfersSeen []int
	// idPad, when set, pads every echoed account ID to this many bytes, which
	// is how a test makes a response outgrow gRPC's message-size limit without
	// building a batch big enough to do it honestly.
	idPad int
}

func (s *stubLedger) setIDPad(n int) {
	s.mu.Lock()
	s.idPad = n
	s.mu.Unlock()
}

func (s *stubLedger) CreateAccounts(_ context.Context, req *ledgerv1.CreateAccountsRequest) (*ledgerv1.CreateAccountsResponse, error) {
	n := len(req.GetAccounts())
	s.mu.Lock()
	s.accountsSeen = append(s.accountsSeen, n)
	pad := s.idPad
	s.mu.Unlock()

	created := make([]*ledgerv1.Account, n)
	for i := range created {
		id := strconv.Itoa(i + 1)
		if pad > len(id) {
			id += strings.Repeat("0", pad-len(id))
		}
		created[i] = &ledgerv1.Account{Id: id}
	}
	return &ledgerv1.CreateAccountsResponse{Created: created}, nil
}

func (s *stubLedger) CreateTransfers(_ context.Context, req *ledgerv1.CreateTransfersRequest) (*ledgerv1.CreateTransfersResponse, error) {
	n := len(req.GetTransfers())
	s.mu.Lock()
	s.transfersSeen = append(s.transfersSeen, n)
	s.mu.Unlock()

	created := make([]*ledgerv1.Transfer, n)
	for i := range created {
		created[i] = &ledgerv1.Transfer{Id: strconv.Itoa(i + 1)}
	}
	return &ledgerv1.CreateTransfersResponse{Created: created}, nil
}

func (s *stubLedger) seen() ([]int, []int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.accountsSeen), slices.Clone(s.transfersSeen)
}

// newStubLedgerTransport stands a stub ledger up on a local port and points a
// one-connection gRPC transport at it.
func newStubLedgerTransport(t *testing.T, cfg config) (*grpcTransport, *stubLedger) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("error listening: %v", err)
	}
	stub := &stubLedger{}
	srv := grpc.NewServer()
	ledgerv1.RegisterAccountServiceServer(srv, stub)
	ledgerv1.RegisterTransferServiceServer(srv, stub)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	cfg.target = lis.Addr().String()
	cfg.grpcConns = 1
	tr, err := newGRPCTransport(cfg)
	if err != nil {
		t.Fatalf("error building the gRPC transport: %v", err)
	}
	t.Cleanup(func() { _ = tr.close() })

	return tr, stub
}

// TestGRPCChunkedCreatesSubmitOversizedBatches checks the batch mechanism —
// the way this tool asks for a big request — reaches the wire over gRPC just
// as it does over HTTP: with the ratio at 1 every create call submits one
// batch of -chunk-batch-size items, and is reported under the chunked label.
func TestGRPCChunkedCreatesSubmitOversizedBatches(t *testing.T) {
	cfg := testConfig()
	cfg.accountBatchRatio = 1
	cfg.transferBatchRatio = 1
	cfg.chunkBatchSize = maxDataSize + 50

	tr, stub := newStubLedgerTransport(t, cfg)
	p := newPool()
	ctx := context.Background()

	accRes := scenarioAccountCreate(ctx, tr, cfg, p)
	if !accRes.success {
		t.Fatalf("oversized account create failed: %v", accRes.err)
	}
	if want := grpcLabels[opAccountCreateChunked]; accRes.endpoint != want {
		t.Errorf("got endpoint %q, want %q", accRes.endpoint, want)
	}
	if got := p.accountLen(); got != cfg.chunkBatchSize {
		t.Errorf("got %d accounts in the pool, want the %d created ones", got, cfg.chunkBatchSize)
	}

	txRes := scenarioTransferCreate(ctx, tr, cfg, p)
	if !txRes.success {
		t.Fatalf("oversized transfer create failed: %v", txRes.err)
	}
	if want := grpcLabels[opTransferCreateChunked]; txRes.endpoint != want {
		t.Errorf("got endpoint %q, want %q", txRes.endpoint, want)
	}
	if got := p.transferLen(); got != cfg.chunkBatchSize {
		t.Errorf("got %d transfers in the pool, want the %d created ones", got, cfg.chunkBatchSize)
	}

	accounts, transfers := stub.seen()
	if len(accounts) != 1 || accounts[0] != cfg.chunkBatchSize {
		t.Errorf("server saw account batches %v, want exactly one of %d", accounts, cfg.chunkBatchSize)
	}
	if len(transfers) != 1 || transfers[0] != cfg.chunkBatchSize {
		t.Errorf("server saw transfer batches %v, want exactly one of %d", transfers, cfg.chunkBatchSize)
	}
}

// TestGRPCSmallCreatesStaySmall is the other half: with the ratio at 0 the
// create scenarios submit realistic batches under the plain label, so the
// oversized path really is opt-in.
func TestGRPCSmallCreatesStaySmall(t *testing.T) {
	cfg := testConfig()
	cfg.accountBatchRatio = 0
	cfg.transferBatchRatio = 0

	tr, stub := newStubLedgerTransport(t, cfg)
	p := newPool()
	ctx := context.Background()

	accRes := scenarioAccountCreate(ctx, tr, cfg, p)
	if want := grpcLabels[opAccountCreate]; accRes.endpoint != want {
		t.Errorf("got endpoint %q, want %q", accRes.endpoint, want)
	}

	// A small account create yields 1 to 3 accounts, and a transfer needs two
	// to sit between, so the pool is topped up rather than left to chance.
	p.addAccounts([]string{"1001", "1002"})
	txRes := scenarioTransferCreate(ctx, tr, cfg, p)
	if txRes.skipped {
		t.Fatal("transfer create was skipped despite a populated pool")
	}
	if want := grpcLabels[opTransferCreate]; txRes.endpoint != want {
		t.Errorf("got endpoint %q, want %q", txRes.endpoint, want)
	}

	accounts, transfers := stub.seen()
	if len(accounts) != 1 || accounts[0] < 1 || accounts[0] > 3 {
		t.Errorf("server saw account batches %v, want exactly one of 1..3 items", accounts)
	}
	if len(transfers) != 1 || transfers[0] != 1 {
		t.Errorf("server saw transfer batches %v, want exactly one of 1 item", transfers)
	}
}

// TestGRPCOversizedResponseIsReportedHonestly pins the accepted consequence of
// leaving grpc-go's message-size limits alone: a batch big enough to outgrow
// them fails the call, and the report counts it as resource_exhausted rather
// than as some unnamed "other".
func TestGRPCOversizedResponseIsReportedHonestly(t *testing.T) {
	cfg := testConfig()
	cfg.accountBatchRatio = 1
	cfg.chunkBatchSize = 1

	tr, stub := newStubLedgerTransport(t, cfg)
	// 8 MiB of echoed ID puts the response comfortably past grpc-go's 4 MiB
	// client default, the way a large enough -chunk-batch-size would.
	stub.setIDPad(8 << 20)
	p := newPool()

	res := scenarioAccountCreate(context.Background(), tr, cfg, p)
	if res.success {
		t.Fatal("got a successful call for a response past the message-size limit")
	}
	if got := tr.classifyErr(res.err); got != "resource_exhausted" {
		t.Errorf("got error bucket %q (%v), want \"resource_exhausted\"", got, res.err)
	}
	if p.accountLen() != 0 {
		t.Errorf("got %d accounts in the pool, want none from a failed create", p.accountLen())
	}
}

// --- transports satisfy the seam --------------------------------------------

var (
	_ transport = (*httpTransport)(nil)
	_ transport = (*grpcTransport)(nil)
	_ transport = (*fakeTransport)(nil)
)
