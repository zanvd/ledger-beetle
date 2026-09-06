package httpsrv

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServer_Health(t *testing.T) {
	tests := []struct {
		name           string
		shuttingDown   bool
		expectedCode   int
		expectedStatus string
	}{
		{
			name:           "serving while running",
			expectedCode:   http.StatusOK,
			expectedStatus: statusServing,
		},
		{
			name:           "not serving while shutting down",
			shuttingDown:   true,
			expectedCode:   http.StatusServiceUnavailable,
			expectedStatus: statusNotServing,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{}
			s.shuttingDown.Store(tt.shuttingDown)

			res, err := s.health(httptest.NewRequest(http.MethodGet, "/health", nil))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.Code != tt.expectedCode {
				t.Errorf("expected code %d, got %d", tt.expectedCode, res.Code)
			}
			if res.Data.Status != tt.expectedStatus {
				t.Errorf("expected status %q, got %q", tt.expectedStatus, res.Data.Status)
			}
		})
	}
}

func TestServer_HealthRoute(t *testing.T) {
	srv := NewServer(slog.New(slog.DiscardHandler), mockAccountService{}, mockTransferService{}, "", ServerTimeouts{})

	w := httptest.NewRecorder()
	srv.Mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("expected code %d, got %d (body: %s)", http.StatusOK, w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", ct)
	}

	var res response[HealthResponse]
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("error unmarshaling response: %v", err)
	}
	if res.Code != http.StatusOK {
		t.Errorf("expected body code %d, got %d", http.StatusOK, res.Code)
	}
	if res.Data.Status != statusServing {
		t.Errorf("expected status %q, got %q", statusServing, res.Data.Status)
	}
}

func TestServer_HealthRoute_ReportsNotServingWhileDraining(t *testing.T) {
	srv := NewServer(slog.New(slog.DiscardHandler), mockAccountService{}, mockTransferService{}, "", ServerTimeouts{})
	srv.shuttingDown.Store(true)

	w := httptest.NewRecorder()
	srv.Mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected code %d, got %d (body: %s)", http.StatusServiceUnavailable, w.Code, w.Body)
	}

	var res response[HealthResponse]
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("error unmarshaling response: %v", err)
	}
	if res.Data.Status != statusNotServing {
		t.Errorf("expected status %q, got %q", statusNotServing, res.Data.Status)
	}

	gw := httptest.NewRecorder()
	srv.Mux.ServeHTTP(gw, httptest.NewRequest(http.MethodGet, "/account?id=1", nil))

	var body errorBody
	if err := json.Unmarshal(gw.Body.Bytes(), &body); err != nil {
		t.Fatalf("error unmarshaling response: %v", err)
	}
	if body.Key != "server_shut_down" {
		t.Errorf("expected key %q, got %q", "server_shut_down", body.Key)
	}
}
