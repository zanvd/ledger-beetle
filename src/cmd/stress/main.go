// Command stress load-tests a running ledger-beetle HTTP server. It warms up
// a pool of accounts, then hammers a weighted mix of the create/list/query
// endpoints (POST/GET /account, GET /account/query, GET /account/{id}/balance,
// POST/GET /transfer, GET /transfer/query, GET /account/{id}/transfer) either
// for a fixed duration or a fixed request count, and reports latency,
// throughput and error stats.
//
// The POST /account and POST /transfer scenarios normally submit small,
// realistic batches. Set -account-batch-ratio / -transfer-batch-ratio (both a
// fraction in [0,1], 0 by default) to have that fraction of create calls
// instead submit a single batch larger than the 8189-event cap, exercising
// TigerBeetle's per-request chunking (see chunk.Plan). Those oversized calls
// are reported separately as "POST /account (chunked)" / "POST /transfer
// (chunked)"; the rest stay small.
//
// Usage:
//
// go run ./cmd/stress -h
//
//	go run ./cmd/stress -url http://localhost:8080 -duration 30s -concurrency 50
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"runtime/pprof"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// maxDataSize mirrors account.MaxDataSize/transfer.MaxDataSize: the number of
// events TigerBeetle handles in one physical batch. Duplicated here as a
// local constant rather than imported, matching the e2e package's convention
// of not reaching into repository internals from outside the module (see
// chunk.md's e2e section) — cmd/stress only ever talks to the server over
// HTTP.
const maxDataSize = 8189

type config struct {
	baseURL        string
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
}

func run() error {
	var cfg config
	flag.StringVar(&cfg.baseURL, "url", "http://localhost:8080", "base URL of the ledger-beetle HTTP server")
	flag.DurationVar(&cfg.duration, "duration", 30*time.Second, "how long to run the load phase (ignored if -requests is set)")
	flag.IntVar(&cfg.requests, "requests", 0, "total number of requests to send in the load phase (overrides -duration)")
	flag.IntVar(&cfg.concurrency, "concurrency", 50, "number of concurrent workers")
	flag.DurationVar(&cfg.timeout, "timeout", 10*time.Second, "per-request timeout")
	flag.IntVar(&cfg.seedAccounts, "seed-accounts", 20, "accounts to create during warm-up, used as debit/credit candidates for transfers")
	flag.UintVar(&cfg.ledger, "ledger", 1, "ledger ID used for created accounts/transfers")
	flag.IntVar(&cfg.rps, "rps", 0, "cap aggregate requests/sec across all workers (0 = unbounded)")
	flag.DurationVar(&cfg.rampUp, "ramp-up", 0, "spread worker start times evenly over this duration instead of launching all -concurrency workers at once (0 = instant burst)")
	flag.StringVar(&cfg.jsonOut, "json-out", "", "optional path to also write the report as JSON")
	flag.StringVar(&cfg.cpuProfile, "cpuprofile", "", "write a CPU profile of the load phase to this file (view with 'go tool pprof -http=:0 <file>')")
	flag.IntVar(&cfg.wAccountCreate, "w-account-create", 1, "relative weight of POST /account in the load mix")
	flag.IntVar(&cfg.wAccountList, "w-account-list", 2, "relative weight of GET /account in the load mix")
	flag.IntVar(&cfg.wAccountQuery, "w-account-query", 1, "relative weight of GET /account/query in the load mix")
	flag.IntVar(&cfg.wAccountBalance, "w-account-balance", 1, "relative weight of GET /account/{id}/balance in the load mix")
	flag.IntVar(&cfg.wTransferCreate, "w-transfer-create", 5, "relative weight of POST /transfer in the load mix")
	flag.IntVar(&cfg.wTransferList, "w-transfer-list", 2, "relative weight of GET /transfer in the load mix")
	flag.IntVar(&cfg.wTransferQuery, "w-transfer-query", 1, "relative weight of GET /transfer/query in the load mix")
	flag.IntVar(&cfg.wTransferByAccount, "w-transfer-by-account", 1, "relative weight of GET /account/{id}/transfer in the load mix")
	flag.Float64Var(&cfg.accountBatchRatio, "account-batch-ratio", 0, "fraction (0..1) of POST /account calls that submit one oversized batch of -chunk-batch-size items (exercising chunk.Plan's multi-chunk path) instead of a small realistic batch; 0 disables it")
	flag.Float64Var(&cfg.transferBatchRatio, "transfer-batch-ratio", 0, "fraction (0..1) of POST /transfer calls that submit one oversized batch of -chunk-batch-size items (exercising chunk.Plan's multi-chunk path) instead of a single transfer; 0 disables it")
	flag.IntVar(&cfg.listIDsMax, "list-ids-max", 5, "each GET /account or GET /transfer list call requests a random count of IDs between 1 and this value (clamped to TigerBeetle's per-request cap)")
	flag.IntVar(&cfg.chunkBatchSize, "chunk-batch-size", maxDataSize+50, "items submitted per oversized create call; only meaningful with -account-batch-ratio/-transfer-batch-ratio > 0")
	flag.Parse()

	if cfg.concurrency < 1 {
		return fmt.Errorf("-concurrency must be >= 1")
	}
	if cfg.rampUp > 0 && cfg.requests <= 0 && cfg.rampUp >= cfg.duration {
		fmt.Fprintf(os.Stderr, "warning: -ramp-up (%s) >= -duration (%s); most workers will get little or no time at full concurrency\n", cfg.rampUp, cfg.duration)
	}
	if cfg.listIDsMax < 1 {
		return fmt.Errorf("-list-ids-max must be >= 1")
	}
	if cfg.listIDsMax > maxDataSize {
		fmt.Fprintf(os.Stderr, "warning: -list-ids-max (%d) exceeds TigerBeetle's per-request cap (%d); clamping\n", cfg.listIDsMax, maxDataSize)
		cfg.listIDsMax = maxDataSize
	}
	if cfg.accountBatchRatio < 0 || cfg.accountBatchRatio > 1 {
		return fmt.Errorf("-account-batch-ratio must be between 0 and 1")
	}
	if cfg.transferBatchRatio < 0 || cfg.transferBatchRatio > 1 {
		return fmt.Errorf("-transfer-batch-ratio must be between 0 and 1")
	}
	if (cfg.accountBatchRatio > 0 || cfg.transferBatchRatio > 0) && cfg.chunkBatchSize <= maxDataSize {
		fmt.Fprintf(os.Stderr, "warning: -chunk-batch-size (%d) does not exceed the per-request cap (%d); the oversized create calls won't actually exercise chunk.Plan's multi-chunk path\n", cfg.chunkBatchSize, maxDataSize)
	}
	cfg.baseURL = strings.TrimRight(cfg.baseURL, "/")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := &http.Client{
		Timeout: cfg.timeout,
		Transport: &http.Transport{
			MaxIdleConns:        cfg.concurrency * 2,
			MaxIdleConnsPerHost: cfg.concurrency * 2,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	pool := newPool()

	fmt.Printf("Warming up: seeding %d accounts against %s ...\n", cfg.seedAccounts, cfg.baseURL)
	seedResults, seedElapsed := seed(ctx, client, cfg, pool)
	seedStats := summarize(seedResults, seedElapsed)
	if seedStats.Completed == 0 {
		return fmt.Errorf("warm-up failed: 0/%d account creation requests succeeded, is the server up at %s?", seedStats.Total, cfg.baseURL)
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

	loadResults, elapsed := loadTest(ctx, client, cfg, pool)

	if cfg.cpuProfile != "" {
		pprof.StopCPUProfile()
		fmt.Printf("\nCPU profile written to %s (inspect with: go tool pprof -http=:0 %s)\n", cfg.cpuProfile, cfg.cpuProfile)
	}

	stats := summarize(loadResults, elapsed)

	fmt.Println()
	printReport("Load test — overall", stats, true)
	for _, endpoint := range []string{
		"POST /account", "GET /account", "GET /account/query", "GET /account/{id}/balance", "POST /account (chunked)",
		"POST /transfer", "GET /transfer", "GET /transfer/query", "GET /account/{id}/transfer", "POST /transfer (chunked)",
	} {
		var subset []result
		for _, r := range loadResults {
			if r.endpoint == endpoint {
				subset = append(subset, r)
			}
		}
		if len(subset) == 0 {
			continue
		}
		s := summarize(subset, elapsed)
		fmt.Println()
		printReport("Load test — "+endpoint, s, false)
	}

	if cfg.jsonOut != "" {
		if err := writeJSONReport(cfg.jsonOut, seedStats, stats); err != nil {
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

// --- account/transfer ID pool, shared across workers -----------------------

type pool struct {
	mu        sync.RWMutex
	accounts  []string
	transfers []string
}

func newPool() *pool { return &pool{} }

func (p *pool) addAccounts(ids []string) {
	if len(ids) == 0 {
		return
	}
	p.mu.Lock()
	p.accounts = append(p.accounts, ids...)
	p.mu.Unlock()
}

func (p *pool) addTransfers(ids []string) {
	if len(ids) == 0 {
		return
	}
	p.mu.Lock()
	p.transfers = append(p.transfers, ids...)
	p.mu.Unlock()
}

func (p *pool) accountLen() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.accounts)
}

// randomAccounts returns up to n distinct account IDs, order randomized.
func (p *pool) randomAccounts(n int) []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return sampleDistinct(p.accounts, n)
}

func (p *pool) randomTransfers(n int) []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return sampleDistinct(p.transfers, n)
}

// sampleDistinct picks up to n distinct elements from src at random. Callers
// only ever ask for a handful (<=5) out of a pool that grows into the tens of
// thousands over a run, so this uses rejection sampling with a small "seen"
// slice rather than rand.Perm(len(src)), which would shuffle (and allocate)
// the entire pool just to keep a handful of elements from it.
func sampleDistinct(src []string, n int) []string {
	if n > len(src) {
		n = len(src)
	}
	if n <= 0 {
		return nil
	}
	out := make([]string, 0, n)
	seen := make([]int, 0, n)
	for len(out) < n {
		idx := rand.IntN(len(src))
		if slices.Contains(seen, idx) {
			continue
		}
		seen = append(seen, idx)
		out = append(out, src[idx])
	}
	return out
}

// --- HTTP scenarios ----------------------------------------------------

type result struct {
	endpoint  string
	latency   time.Duration
	status    int
	success   bool
	skipped   bool
	bizFailed int
	err       error
}

func doRequest(ctx context.Context, client *http.Client, method, url string, body []byte) (status int, respBody []byte, latency time.Duration, err error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return 0, nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, time.Since(start), err
	}
	defer resp.Body.Close()
	b, rerr := io.ReadAll(resp.Body)
	latency = time.Since(start)
	if rerr != nil {
		return resp.StatusCode, nil, latency, rerr
	}
	return resp.StatusCode, b, latency, nil
}

type createEnvelope struct {
	Data struct {
		Created []struct {
			ID string `json:"id"`
		} `json:"created"`
		Failed []json.RawMessage `json:"failed"`
	} `json:"data"`
}

// doAccountCreate posts n new accounts under the given endpoint label,
// feeding any created IDs back into the pool. scenarioAccountCreate calls it
// with a small, realistic n, or — for the -account-batch-ratio fraction of
// calls — with an oversized n meant to exercise chunk.Plan's multi-chunk path.
func doAccountCreate(ctx context.Context, client *http.Client, cfg config, p *pool, n int, endpoint string) result {
	reqs := make([]map[string]any, n)
	for i := range reqs {
		reqs[i] = map[string]any{"ledger": cfg.ledger, "code": 1 + rand.IntN(50)}
	}
	body, _ := json.Marshal(reqs)

	status, respBody, lat, err := doRequest(ctx, client, http.MethodPost, cfg.baseURL+"/account", body)
	res := result{endpoint: endpoint, latency: lat, status: status, err: err}
	if err != nil {
		return res
	}
	res.success = status == http.StatusCreated
	if res.success {
		var env createEnvelope
		if jerr := json.Unmarshal(respBody, &env); jerr == nil {
			ids := make([]string, 0, len(env.Data.Created))
			for _, c := range env.Data.Created {
				ids = append(ids, c.ID)
			}
			p.addAccounts(ids)
			res.bizFailed = len(env.Data.Failed)
		}
	}
	return res
}

// scenarioAccountCreate posts a small, realistic batch of accounts. With
// probability cfg.accountBatchRatio it instead submits a single batch larger
// than TigerBeetle's per-request cap (-chunk-batch-size, > maxDataSize by
// default), forcing the server's account.Repository.create to split it into
// multiple chunk.Plan chunks; those calls are labelled "POST /account
// (chunked)" so they're reported apart from the small ones. The oversized
// path is off by default (see -account-batch-ratio).
func scenarioAccountCreate(ctx context.Context, client *http.Client, cfg config, p *pool) result {
	if cfg.accountBatchRatio > 0 && rand.Float64() < cfg.accountBatchRatio {
		return doAccountCreate(ctx, client, cfg, p, cfg.chunkBatchSize, "POST /account (chunked)")
	}
	return doAccountCreate(ctx, client, cfg, p, 1+rand.IntN(3), "POST /account")
}

func scenarioAccountList(ctx context.Context, client *http.Client, cfg config, p *pool) result {
	ids := p.randomAccounts(1 + rand.IntN(cfg.listIDsMax))
	if len(ids) == 0 {
		return result{endpoint: "GET /account", skipped: true}
	}
	url := cfg.baseURL + "/account?id=" + strings.Join(ids, ",")
	status, _, lat, err := doRequest(ctx, client, http.MethodGet, url, nil)
	res := result{endpoint: "GET /account", latency: lat, status: status, err: err}
	res.success = err == nil && status == http.StatusOK
	return res
}

func scenarioAccountQuery(ctx context.Context, client *http.Client, cfg config, p *pool) result {
	url := fmt.Sprintf("%s/account/query?ledger=%d&limit=20", cfg.baseURL, cfg.ledger)
	status, _, lat, err := doRequest(ctx, client, http.MethodGet, url, nil)
	res := result{endpoint: "GET /account/query", latency: lat, status: status, err: err}
	res.success = err == nil && status == http.StatusOK
	return res
}

func scenarioAccountBalance(ctx context.Context, client *http.Client, cfg config, p *pool) result {
	ids := p.randomAccounts(1)
	if len(ids) == 0 {
		return result{endpoint: "GET /account/{id}/balance", skipped: true}
	}
	url := fmt.Sprintf("%s/account/%s/balance?limit=20", cfg.baseURL, ids[0])
	status, _, lat, err := doRequest(ctx, client, http.MethodGet, url, nil)
	res := result{endpoint: "GET /account/{id}/balance", latency: lat, status: status, err: err}
	res.success = err == nil && status == http.StatusOK
	return res
}

// doTransferCreate posts n new transfers between two randomly sampled
// accounts under the given endpoint label, feeding created IDs back into the
// pool. scenarioTransferCreate calls it with n == 1, or — for the
// -transfer-batch-ratio fraction of calls — with an oversized n meant to
// exercise chunk.Plan's multi-chunk path.
func doTransferCreate(ctx context.Context, client *http.Client, cfg config, p *pool, n int, endpoint string) result {
	ids := p.randomAccounts(2)
	if len(ids) < 2 {
		return result{endpoint: endpoint, skipped: true}
	}
	reqs := make([]map[string]any, n)
	for i := range reqs {
		debit, credit := ids[0], ids[1]
		if rand.IntN(2) == 0 {
			debit, credit = credit, debit
		}
		reqs[i] = map[string]any{
			"debit_account_id":  debit,
			"credit_account_id": credit,
			"amount":            strconv.Itoa(1 + rand.IntN(1000)),
			"ledger":            cfg.ledger,
			"code":              1,
		}
	}
	body, _ := json.Marshal(reqs)

	status, respBody, lat, err := doRequest(ctx, client, http.MethodPost, cfg.baseURL+"/transfer", body)
	res := result{endpoint: endpoint, latency: lat, status: status, err: err}
	if err != nil {
		return res
	}
	res.success = status == http.StatusCreated
	if res.success {
		var env createEnvelope
		if jerr := json.Unmarshal(respBody, &env); jerr == nil {
			ids := make([]string, 0, len(env.Data.Created))
			for _, c := range env.Data.Created {
				ids = append(ids, c.ID)
			}
			p.addTransfers(ids)
			res.bizFailed = len(env.Data.Failed)
		}
	}
	return res
}

// scenarioTransferCreate posts a single transfer. With probability
// cfg.transferBatchRatio it instead submits a single batch larger than
// TigerBeetle's per-request cap (-chunk-batch-size, > maxDataSize by
// default), forcing the server's transfer.Repository.create to split it into
// multiple chunk.Plan chunks; those calls are labelled "POST /transfer
// (chunked)" so they're reported apart from the single ones. The oversized
// path is off by default (see -transfer-batch-ratio).
func scenarioTransferCreate(ctx context.Context, client *http.Client, cfg config, p *pool) result {
	if cfg.transferBatchRatio > 0 && rand.Float64() < cfg.transferBatchRatio {
		return doTransferCreate(ctx, client, cfg, p, cfg.chunkBatchSize, "POST /transfer (chunked)")
	}
	return doTransferCreate(ctx, client, cfg, p, 1, "POST /transfer")
}

func scenarioTransferList(ctx context.Context, client *http.Client, cfg config, p *pool) result {
	ids := p.randomTransfers(1 + rand.IntN(cfg.listIDsMax))
	if len(ids) == 0 {
		return result{endpoint: "GET /transfer", skipped: true}
	}
	url := cfg.baseURL + "/transfer?id=" + strings.Join(ids, ",")
	status, _, lat, err := doRequest(ctx, client, http.MethodGet, url, nil)
	res := result{endpoint: "GET /transfer", latency: lat, status: status, err: err}
	res.success = err == nil && status == http.StatusOK
	return res
}

func scenarioTransferQuery(ctx context.Context, client *http.Client, cfg config, p *pool) result {
	url := fmt.Sprintf("%s/transfer/query?ledger=%d&limit=20", cfg.baseURL, cfg.ledger)
	status, _, lat, err := doRequest(ctx, client, http.MethodGet, url, nil)
	res := result{endpoint: "GET /transfer/query", latency: lat, status: status, err: err}
	res.success = err == nil && status == http.StatusOK
	return res
}

func scenarioTransferByAccount(ctx context.Context, client *http.Client, cfg config, p *pool) result {
	ids := p.randomAccounts(1)
	if len(ids) == 0 {
		return result{endpoint: "GET /account/{id}/transfer", skipped: true}
	}
	url := fmt.Sprintf("%s/account/%s/transfer?limit=20", cfg.baseURL, ids[0])
	status, _, lat, err := doRequest(ctx, client, http.MethodGet, url, nil)
	res := result{endpoint: "GET /account/{id}/transfer", latency: lat, status: status, err: err}
	res.success = err == nil && status == http.StatusOK
	return res
}

// --- warm-up -------------------------------------------------------------

func seed(ctx context.Context, client *http.Client, cfg config, p *pool) ([]result, time.Duration) {
	var (
		mu      sync.Mutex
		results []result
		wg      sync.WaitGroup
	)
	sem := make(chan struct{}, min(cfg.concurrency, 10))
	maxAttempts := cfg.seedAccounts*3 + 10
	start := time.Now()
	for i := 0; i < maxAttempts && p.accountLen() < cfg.seedAccounts; i++ {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			r := scenarioAccountCreate(ctx, client, cfg, p)
			mu.Lock()
			results = append(results, r)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results, time.Since(start)
}

// --- load phase ------------------------------------------------------------

type weightedScenario struct {
	fn     func(context.Context, *http.Client, config, *pool) result
	weight int
}

func buildMix(cfg config) []weightedScenario {
	return []weightedScenario{
		{scenarioAccountCreate, cfg.wAccountCreate},
		{scenarioAccountList, cfg.wAccountList},
		{scenarioAccountQuery, cfg.wAccountQuery},
		{scenarioAccountBalance, cfg.wAccountBalance},
		{scenarioTransferCreate, cfg.wTransferCreate},
		{scenarioTransferList, cfg.wTransferList},
		{scenarioTransferQuery, cfg.wTransferQuery},
		{scenarioTransferByAccount, cfg.wTransferByAccount},
	}
}

func pickScenario(mix []weightedScenario, total int) func(context.Context, *http.Client, config, *pool) result {
	r := rand.IntN(total)
	for _, s := range mix {
		if r < s.weight {
			return s.fn
		}
		r -= s.weight
	}
	return mix[len(mix)-1].fn
}

func loadTest(ctx context.Context, client *http.Client, cfg config, p *pool) ([]result, time.Duration) {
	mix := buildMix(cfg)
	total := 0
	for _, s := range mix {
		total += s.weight
	}
	if total <= 0 {
		total = 1
		mix = []weightedScenario{{scenarioAccountList, 1}}
	}

	var limiter <-chan time.Time
	if cfg.rps > 0 {
		t := time.NewTicker(time.Second / time.Duration(cfg.rps))
		defer t.Stop()
		limiter = t.C
	}

	var jobs chan struct{}
	if cfg.requests > 0 {
		jobs = make(chan struct{}, cfg.requests)
		for i := 0; i < cfg.requests; i++ {
			jobs <- struct{}{}
		}
		close(jobs)
	}

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		results   = make([]result, 0, max(cfg.requests, 1024))
		completed atomic.Int64
		failed    atomic.Int64
	)

	start := time.Now()
	var deadline time.Time
	if cfg.requests <= 0 {
		deadline = start.Add(cfg.duration)
	}

	// Spread worker start times evenly across cfg.rampUp instead of firing
	// all cfg.concurrency workers in the same instant, so a high-concurrency
	// run doesn't hit the server as a single burst indistinguishable from a
	// steady-state load of the same size.
	var perWorkerDelay time.Duration
	if cfg.rampUp > 0 {
		perWorkerDelay = cfg.rampUp / time.Duration(cfg.concurrency)
	}

	progressDone := make(chan struct{})
	go reportProgress(start, &completed, &failed, progressDone)

	for w := 0; w < cfg.concurrency; w++ {
		wg.Add(1)
		go func(startDelay time.Duration) {
			defer wg.Done()
			if startDelay > 0 {
				select {
				case <-time.After(startDelay):
				case <-ctx.Done():
					return
				}
			}
			local := make([]result, 0, 256)
			for {
				if jobs != nil {
					if _, ok := <-jobs; !ok {
						break
					}
				} else {
					if ctx.Err() != nil || time.Now().After(deadline) {
						break
					}
				}
				if limiter != nil {
					select {
					case <-limiter:
					case <-ctx.Done():
					}
				}
				if ctx.Err() != nil {
					break
				}

				fn := pickScenario(mix, total)
				r := fn(ctx, client, cfg, p)
				local = append(local, r)
				switch {
				case r.skipped:
				case r.success:
					completed.Add(1)
				default:
					failed.Add(1)
				}
			}
			mu.Lock()
			results = append(results, local...)
			mu.Unlock()
		}(time.Duration(w) * perWorkerDelay)
	}
	wg.Wait()
	close(progressDone)
	elapsed := time.Since(start)

	return results, elapsed
}

func reportProgress(start time.Time, completed, failed *atomic.Int64, done <-chan struct{}) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			c, f := completed.Load(), failed.Load()
			elapsed := time.Since(start).Seconds()
			rps := float64(c+f) / elapsed
			fmt.Printf("  ... %ds elapsed, %d completed, %d failed, %.1f req/s\n", int(elapsed), c, f, rps)
		}
	}
}

// --- stats -----------------------------------------------------------------

type stats struct {
	Endpoint    string         `json:"endpoint,omitempty"`
	Total       int            `json:"total"`
	Completed   int            `json:"completed"`
	Failed      int            `json:"failed"`
	Skipped     int            `json:"skipped"`
	BizFailed   int            `json:"business_failed"`
	SuccessRate float64        `json:"success_rate_pct"`
	Elapsed     time.Duration  `json:"-"`
	ElapsedSec  float64        `json:"elapsed_sec"`
	RPS         float64        `json:"requests_per_sec"`
	AvgLatency  time.Duration  `json:"-"`
	MinLatency  time.Duration  `json:"-"`
	MaxLatency  time.Duration  `json:"-"`
	P50         time.Duration  `json:"-"`
	P90         time.Duration  `json:"-"`
	P95         time.Duration  `json:"-"`
	P99         time.Duration  `json:"-"`
	AvgMs       float64        `json:"avg_latency_ms"`
	MinMs       float64        `json:"min_latency_ms"`
	MaxMs       float64        `json:"max_latency_ms"`
	P50Ms       float64        `json:"p50_latency_ms"`
	P90Ms       float64        `json:"p90_latency_ms"`
	P95Ms       float64        `json:"p95_latency_ms"`
	P99Ms       float64        `json:"p99_latency_ms"`
	ErrorsByMsg map[string]int `json:"errors,omitempty"`
	StatusCodes map[string]int `json:"status_codes,omitempty"`
}

func summarize(results []result, elapsed time.Duration) stats {
	s := stats{Total: len(results), Elapsed: elapsed, ErrorsByMsg: map[string]int{}, StatusCodes: map[string]int{}}
	latencies := make([]time.Duration, 0, len(results))

	for _, r := range results {
		switch {
		case r.skipped:
			s.Skipped++
			continue
		case r.success:
			s.Completed++
		default:
			s.Failed++
			if r.err != nil {
				s.ErrorsByMsg[classifyErr(r.err)]++
			} else {
				s.StatusCodes[strconv.Itoa(r.status)]++
			}
		}
		s.BizFailed += r.bizFailed
		if r.latency > 0 {
			latencies = append(latencies, r.latency)
		}
	}

	measured := s.Completed + s.Failed
	if measured > 0 {
		s.SuccessRate = 100 * float64(s.Completed) / float64(measured)
	}

	if len(latencies) > 0 {
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		var sum time.Duration
		for _, l := range latencies {
			sum += l
		}
		s.AvgLatency = sum / time.Duration(len(latencies))
		s.MinLatency = latencies[0]
		s.MaxLatency = latencies[len(latencies)-1]
		s.P50 = percentile(latencies, 50)
		s.P90 = percentile(latencies, 90)
		s.P95 = percentile(latencies, 95)
		s.P99 = percentile(latencies, 99)
	}

	if s.Elapsed > 0 {
		s.ElapsedSec = s.Elapsed.Seconds()
		s.RPS = float64(measured) / s.Elapsed.Seconds()
	}
	s.AvgMs = ms(s.AvgLatency)
	s.MinMs = ms(s.MinLatency)
	s.MaxMs = ms(s.MaxLatency)
	s.P50Ms = ms(s.P50)
	s.P90Ms = ms(s.P90)
	s.P95Ms = ms(s.P95)
	s.P99Ms = ms(s.P99)

	return s
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := (p * (len(sorted) - 1)) / 100
	return sorted[idx]
}

func classifyErr(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded"):
		return "timeout"
	case strings.Contains(msg, "connection refused"):
		return "connection_refused"
	case strings.Contains(msg, "EOF"):
		return "connection_closed"
	default:
		return "other: " + msg
	}
}

func printReport(title string, s stats, showThroughput bool) {
	fmt.Printf("=== %s ===\n", title)
	fmt.Printf("total requests   : %d (completed=%d, failed=%d, skipped=%d)\n", s.Total, s.Completed, s.Failed, s.Skipped)
	fmt.Printf("success rate     : %.2f%%\n", s.SuccessRate)
	if s.BizFailed > 0 {
		fmt.Printf("business failures: %d (2xx response, but individual items rejected)\n", s.BizFailed)
	}
	if s.Elapsed > 0 {
		fmt.Printf("elapsed          : %s\n", s.Elapsed.Round(time.Millisecond))
		if showThroughput {
			fmt.Printf("throughput       : %.2f req/s\n", s.RPS)
		}
	}
	if s.Completed+s.Failed > 0 {
		fmt.Printf("latency (avg)    : %.2fms\n", s.AvgMs)
		fmt.Printf("latency (min/max): %.2fms / %.2fms\n", s.MinMs, s.MaxMs)
		fmt.Printf("latency p50/p90  : %.2fms / %.2fms\n", s.P50Ms, s.P90Ms)
		fmt.Printf("latency p95/p99  : %.2fms / %.2fms\n", s.P95Ms, s.P99Ms)
	}
	if len(s.StatusCodes) > 0 {
		fmt.Printf("failed statuses  : %s\n", formatCounts(s.StatusCodes))
	}
	if len(s.ErrorsByMsg) > 0 {
		fmt.Printf("errors           : %s\n", formatCounts(s.ErrorsByMsg))
	}
}

func formatCounts(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

func writeJSONReport(path string, seedStats, loadStats stats) error {
	out := struct {
		Warmup stats `json:"warmup"`
		Load   stats `json:"load"`
	}{Warmup: seedStats, Load: loadStats}

	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
