package httpsrv

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func newDocsTestServer() *Server {
	return NewServer(slog.New(slog.DiscardHandler), mockAccountService{}, mockTransferService{}, "", ServerTimeouts{})
}

func TestServer_OpenAPIRoute(t *testing.T) {
	srv := newDocsTestServer()

	rec := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, openapiPath, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got, want := rec.Header().Get("Content-Type"), mimeYAML; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}

	var spec struct {
		OpenAPI string         `yaml:"openapi"`
		Paths   map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("body is not valid YAML: %v", err)
	}
	if !strings.HasPrefix(spec.OpenAPI, "3.1") {
		t.Errorf("openapi version = %q, want a 3.1 document", spec.OpenAPI)
	}
	if len(spec.Paths) == 0 {
		t.Error("spec describes no paths")
	}
}

func TestServer_DocsRoute(t *testing.T) {
	srv := newDocsTestServer()

	rec := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, docsPath, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := rec.Body.String(); !strings.Contains(body, openapiPath) {
		t.Errorf("docs page does not reference %q", openapiPath)
	}
}

func TestServer_DocsRoute_RedirectsBarePath(t *testing.T) {
	srv := newDocsTestServer()

	rec := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))

	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusPermanentRedirect)
	}
	if got := rec.Header().Get("Location"); got != docsPath {
		t.Errorf("Location = %q, want %q", got, docsPath)
	}
}

func TestServer_DocsRoutes_ServeWhileDraining(t *testing.T) {
	srv := newDocsTestServer()
	srv.shuttingDown.Store(true)

	for _, path := range []string{openapiPath, docsPath} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.Mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
			}
		})
	}
}

func TestServer_DocsRoutes_SetRequestID(t *testing.T) {
	srv := newDocsTestServer()

	for _, path := range []string{openapiPath, docsPath, "/docs"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.Mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			if rec.Header().Get("X-Request-ID") == "" {
				t.Error("X-Request-ID is not set")
			}
		})
	}
}
