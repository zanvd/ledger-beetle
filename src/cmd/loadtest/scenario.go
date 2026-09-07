package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// queryLimit is the page size every filtered read asks for. Kept the same on
// both transports so a run over one is comparable with a run over the other.
const queryLimit = 20

// --- the transport seam ----------------------------------------------------

// op identifies one ledger operation independently of the wire protocol
// carrying it; each transport spells it its own way in the report. The order
// below is the order the per-operation reports are printed in.
type op int

const (
	opAccountCreate op = iota
	opAccountList
	opAccountQuery
	opAccountBalance
	opAccountCreateChunked
	opTransferCreate
	opTransferList
	opTransferQuery
	opTransferByAccount
	opTransferCreateChunked
	numOps
)

// accountSpec is one account of a create request. The shared scenario layer
// builds these so both transports put the same work on the wire; only the
// encoding differs.
type accountSpec struct {
	code uint16
}

// transferSpec is one transfer of a create request. See accountSpec.
type transferSpec struct {
	debit  string
	credit string
	amount string
}

// caller performs the ledger's operations over one wire protocol. Each method
// returns what the call itself observed — latency, whether it succeeded, how
// many items the ledger rejected, the error if any — and the create methods
// additionally return the IDs the ledger assigned. Everything else (which IDs
// to use, which calls go out oversized, feeding created IDs back into the pool,
// stamping the report label) is the shared scenario layer's job, so the
// transports differ only in how a single request is put on the wire.
type caller interface {
	// label names one operation as the report spells it for this transport.
	label(o op) string

	createAccounts(ctx context.Context, specs []accountSpec) ([]string, result)
	listAccounts(ctx context.Context, ids []string) result
	queryAccounts(ctx context.Context) result
	accountBalances(ctx context.Context, id string) result

	createTransfers(ctx context.Context, specs []transferSpec) ([]string, result)
	listTransfers(ctx context.Context, ids []string) result
	queryTransfers(ctx context.Context) result
	transfersByAccount(ctx context.Context, id string) result
}

// transport is a caller plus the run-wide concerns that belong to the protocol
// rather than to a single request.
type transport interface {
	caller

	// classifyErr buckets a failed call into a short, stable name the report
	// can count. The buckets are shared vocabulary across transports, so a
	// timeout reads as "timeout" whichever protocol produced it.
	classifyErr(err error) string

	// forWorker returns the caller load-phase worker i uses. transport that
	// spreads its workers over several connections (gRPC) hands out one bound
	// to worker i's connection; one that pools connections behind a single
	// client (HTTP) hands out itself. Only the transport itself owns the
	// connections — close is called on it alone.
	forWorker(i int) caller

	close() error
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

func (p *pool) transferLen() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.transfers)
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

// --- scenarios --------------------------------------------------------------

// result is one observed call. transport fills in everything but endpoint,
// which the scenario stamps from the operation it ran.
type result struct {
	endpoint  string
	latency   time.Duration
	status    int
	success   bool
	skipped   bool
	bizFailed int
	err       error
}

// doAccountCreate creates n new accounts under the given operation's label,
// feeding any created IDs back into the pool. scenarioAccountCreate calls it
// with a small, realistic n, or — for the -account-batch-ratio fraction of
// calls — with an oversized n meant to exercise chunk.Plan's multi-chunk path.
func doAccountCreate(ctx context.Context, c caller, p *pool, n int, o op) result {
	specs := make([]accountSpec, n)
	for i := range specs {
		specs[i].code = uint16(1 + rand.IntN(50))
	}

	ids, res := c.createAccounts(ctx, specs)
	res.endpoint = c.label(o)
	p.addAccounts(ids)
	return res
}

// scenarioAccountCreate creates a small, realistic batch of accounts. With
// probability cfg.accountBatchRatio it instead submits a single batch larger
// than TigerBeetle's per-request cap (-chunk-batch-size, > maxDataSize by
// default), forcing the server's account.Repository.create to split it into
// multiple chunk.Plan chunks; those calls are labelled "(chunked)" so they're
// reported apart from the small ones. The oversized path is off by default
// (see -account-batch-ratio).
func scenarioAccountCreate(ctx context.Context, c caller, cfg config, p *pool) result {
	if cfg.accountBatchRatio > 0 && rand.Float64() < cfg.accountBatchRatio {
		return doAccountCreate(ctx, c, p, cfg.chunkBatchSize, opAccountCreateChunked)
	}
	return doAccountCreate(ctx, c, p, 1+rand.IntN(3), opAccountCreate)
}

func scenarioAccountList(ctx context.Context, c caller, cfg config, p *pool) result {
	ids := p.randomAccounts(1 + rand.IntN(cfg.listIDsMax))
	if len(ids) == 0 {
		return result{endpoint: c.label(opAccountList), skipped: true}
	}
	res := c.listAccounts(ctx, ids)
	res.endpoint = c.label(opAccountList)
	return res
}

func scenarioAccountQuery(ctx context.Context, c caller, cfg config, p *pool) result {
	res := c.queryAccounts(ctx)
	res.endpoint = c.label(opAccountQuery)
	return res
}

func scenarioAccountBalance(ctx context.Context, c caller, cfg config, p *pool) result {
	ids := p.randomAccounts(1)
	if len(ids) == 0 {
		return result{endpoint: c.label(opAccountBalance), skipped: true}
	}
	res := c.accountBalances(ctx, ids[0])
	res.endpoint = c.label(opAccountBalance)
	return res
}

// doTransferCreate creates n new transfers between two randomly sampled
// accounts under the given operation's label, feeding created IDs back into
// the pool. scenarioTransferCreate calls it with n == 1, or — for the
// -transfer-batch-ratio fraction of calls — with an oversized n meant to
// exercise chunk.Plan's multi-chunk path.
func doTransferCreate(ctx context.Context, c caller, p *pool, n int, o op) result {
	ids := p.randomAccounts(2)
	if len(ids) < 2 {
		return result{endpoint: c.label(o), skipped: true}
	}

	specs := make([]transferSpec, n)
	for i := range specs {
		debit, credit := ids[0], ids[1]
		if rand.IntN(2) == 0 {
			debit, credit = credit, debit
		}
		specs[i] = transferSpec{
			debit:  debit,
			credit: credit,
			amount: strconv.Itoa(1 + rand.IntN(1000)),
		}
	}

	created, res := c.createTransfers(ctx, specs)
	res.endpoint = c.label(o)
	p.addTransfers(created)
	return res
}

// scenarioTransferCreate creates a single transfer. With probability
// cfg.transferBatchRatio it instead submits a single batch larger than
// TigerBeetle's per-request cap (-chunk-batch-size, > maxDataSize by default),
// forcing the server's transfer.Repository.create to split it into multiple
// chunk.Plan chunks; those calls are labelled "(chunked)" so they're reported
// apart from the single ones. The oversized path is off by default (see
// -transfer-batch-ratio).
func scenarioTransferCreate(ctx context.Context, c caller, cfg config, p *pool) result {
	if cfg.transferBatchRatio > 0 && rand.Float64() < cfg.transferBatchRatio {
		return doTransferCreate(ctx, c, p, cfg.chunkBatchSize, opTransferCreateChunked)
	}
	return doTransferCreate(ctx, c, p, 1, opTransferCreate)
}

func scenarioTransferList(ctx context.Context, c caller, cfg config, p *pool) result {
	ids := p.randomTransfers(1 + rand.IntN(cfg.listIDsMax))
	if len(ids) == 0 {
		return result{endpoint: c.label(opTransferList), skipped: true}
	}
	res := c.listTransfers(ctx, ids)
	res.endpoint = c.label(opTransferList)
	return res
}

func scenarioTransferQuery(ctx context.Context, c caller, cfg config, p *pool) result {
	res := c.queryTransfers(ctx)
	res.endpoint = c.label(opTransferQuery)
	return res
}

func scenarioTransferByAccount(ctx context.Context, c caller, cfg config, p *pool) result {
	ids := p.randomAccounts(1)
	if len(ids) == 0 {
		return result{endpoint: c.label(opTransferByAccount), skipped: true}
	}
	res := c.transfersByAccount(ctx, ids[0])
	res.endpoint = c.label(opTransferByAccount)
	return res
}

// --- warm-up -------------------------------------------------------------

func seed(ctx context.Context, c caller, cfg config, p *pool) ([]result, time.Duration) {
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
			r := scenarioAccountCreate(ctx, c, cfg, p)
			mu.Lock()
			results = append(results, r)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results, time.Since(start)
}

// --- load phase ------------------------------------------------------------

type scenarioFunc func(context.Context, caller, config, *pool) result

type weightedScenario struct {
	fn     scenarioFunc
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

func pickScenario(mix []weightedScenario, total int) scenarioFunc {
	r := rand.IntN(total)
	for _, s := range mix {
		if r < s.weight {
			return s.fn
		}
		r -= s.weight
	}
	return mix[len(mix)-1].fn
}

func loadTest(ctx context.Context, t transport, cfg config, p *pool) ([]result, time.Duration) {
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
		tick := time.NewTicker(time.Second / time.Duration(cfg.rps))
		defer tick.Stop()
		limiter = tick.C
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
		go func(c caller, startDelay time.Duration) {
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
				r := fn(ctx, c, cfg, p)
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
		}(t.forWorker(w), time.Duration(w)*perWorkerDelay)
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
