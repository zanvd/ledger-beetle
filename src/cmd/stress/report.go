package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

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

// summarize reduces the observed calls to one report. classify buckets a failed
// call's error and comes from the transport, since what "the same failure"
// means is protocol-specific: an HTTP transport reads the error's text, a gRPC
// one reads the status code.
func summarize(results []result, elapsed time.Duration, classify func(error) string) stats {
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
				s.ErrorsByMsg[classify(r.err)]++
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

// classifyErrMsg buckets an error by what its text says. It is the HTTP
// transport's classifier, and the fallback for a gRPC error that carries no
// status.
func classifyErrMsg(err error) string {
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
		fmt.Printf("business failures: %d (call succeeded, but individual items rejected)\n", s.BizFailed)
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

func writeJSONReport(path, transportName string, seedStats, loadStats stats) error {
	out := struct {
		Transport string `json:"transport"`
		Warmup    stats  `json:"warmup"`
		Load      stats  `json:"load"`
	}{Transport: transportName, Warmup: seedStats, Load: loadStats}

	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
