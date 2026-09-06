//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

var (
	baseURL  string
	grpcAddr string
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	baseURL = os.Getenv("E2E_BASE_URL")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	grpcAddr = os.Getenv("E2E_GRPC_ADDR")
	if grpcAddr == "" {
		grpcAddr = "localhost:9090"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := waitForReady(ctx, baseURL); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: HTTP server never became ready: %v\n", err)
		return 1
	}
	if err := waitForGRPCReady(ctx, grpcAddr); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: gRPC server never became ready: %v\n", err)
		return 1
	}

	return m.Run()
}

// waitForReady polls the server until it responds or ctx is done, since the
// docker-compose stack (TigerBeetle replicas + HTTP server) can take a few
// seconds to become reachable after "up".
func waitForReady(ctx context.Context, baseURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/account?id=0", nil)
	if err != nil {
		return fmt.Errorf("error creating readiness request: %w", err)
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	var lastErr error
	for {
		res, err := http.DefaultClient.Do(req)
		if err == nil {
			res.Body.Close()
			return nil
		}
		lastErr = err

		select {
		case <-ctx.Done():
			return fmt.Errorf("last error: %w", lastErr)
		case <-ticker.C:
		}
	}
}

// waitForGRPCReady polls the gRPC server's health service until it reports
// SERVING or ctx is done.
func waitForGRPCReady(ctx context.Context, addr string) error {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("error creating a gRPC client for %s: %w", addr, err)
	}
	defer conn.Close()

	client := healthpb.NewHealthClient(conn)

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	var lastErr error
	for {
		res, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
		switch {
		case err != nil:
			lastErr = err
		case res.GetStatus() != healthpb.HealthCheckResponse_SERVING:
			lastErr = fmt.Errorf("health status is %s", res.GetStatus())
		default:
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("last error: %w", lastErr)
		case <-ticker.C:
		}
	}
}
