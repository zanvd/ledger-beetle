//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"
)

var baseURL string

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	baseURL = os.Getenv("E2E_BASE_URL")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := waitForReady(ctx, baseURL); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: server never became ready: %v\n", err)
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
