package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestShutdownGuard_BlocksWhenShuttingDown(t *testing.T) {
	s := &Server{}
	s.shuttingDown.Store(true)

	called := false
	next := func(r *http.Request) (*Response[string], error) {
		called = true
		return &Response[string]{Code: http.StatusOK, Data: "ok"}, nil
	}

	guarded := shutdownGuard(s, next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	res, err := guarded(req)

	if called {
		t.Error("expected next handler not to be invoked while shutting down")
	}
	if res != nil {
		t.Errorf("expected nil response, got %+v", res)
	}

	var he *handlerError
	if !errors.As(err, &he) {
		t.Fatalf("expected *handlerError, got %T (%v)", err, err)
	}
	if he.code != http.StatusServiceUnavailable {
		t.Errorf("expected code %d, got %d", http.StatusServiceUnavailable, he.code)
	}
	if he.key != "server_shut_down" {
		t.Errorf("expected key %q, got %q", "server_shut_down", he.key)
	}
}

func TestShutdownGuard_PassesThroughWhenRunning(t *testing.T) {
	s := &Server{}

	want := &Response[string]{Code: http.StatusOK, Data: "ok"}
	next := func(r *http.Request) (*Response[string], error) {
		return want, nil
	}

	guarded := shutdownGuard(s, next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	got, err := guarded(req)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != want {
		t.Errorf("expected response %+v, got %+v", want, got)
	}
}

func TestShutdownGuard_PropagatesNextHandlerError(t *testing.T) {
	s := &Server{}
	wantErr := newHandlerError(http.StatusNotFound, "not_found", "missing")

	next := func(r *http.Request) (*Response[string], error) {
		return nil, wantErr
	}

	guarded := shutdownGuard(s, next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	_, err := guarded(req)

	if err != wantErr {
		t.Errorf("expected error %v, got %v", wantErr, err)
	}
}

func TestJSONMiddleware_HandlerError(t *testing.T) {
	next := func(r *http.Request) (*Response[string], error) {
		return nil, newHandlerError(http.StatusNotFound, "not_found", "user not found")
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected status %d, got %d", http.StatusNotFound, rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", ct)
	}

	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response body is not valid JSON: %v (body: %q)", err, rec.Body.String())
	}
	if body.Key != "not_found" {
		t.Errorf("expected key not_found, got %q", body.Key)
	}
	if body.Msg != "user not found" {
		t.Errorf("expected message %q, got %q", "user not found", body.Msg)
	}
}

func TestJSONMiddleware_GenericError(t *testing.T) {
	next := func(r *http.Request) (*Response[string], error) {
		return nil, errors.New("boom")
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("expected status %d, got %d", http.StatusInternalServerError, rec.Code)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "boom" {
		t.Errorf("expected body %q, got %q", "boom", body)
	}
}

func TestJSONMiddleware_Success(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	next := func(r *http.Request) (*Response[payload], error) {
		return &Response[payload]{Code: http.StatusCreated, Data: payload{Name: "alice"}}, nil
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusCreated {
		t.Errorf("wanted status %d, got %d", http.StatusCreated, rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", ct)
	}

	var body Response[payload]
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response body is not valid JSON: %v (body: %q)", err, rec.Body.String())
	}
	if body.Data.Name != "alice" {
		t.Errorf(" expected body.Data.Name %q, got %q", "alice", body.Data.Name)
	}
	if body.Code != http.StatusCreated {
		t.Errorf("expected body.Code %d, got %d", http.StatusCreated, body.Code)
	}
}

func TestJSONMiddleware_Success_EncodeFailure(t *testing.T) {
	next := func(r *http.Request) (*Response[string], error) {
		return &Response[string]{Code: http.StatusOK, Data: "ok"}, nil
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := &writeFailingResponseWriter{ResponseWriter: httptest.NewRecorder()}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("unexpected panic: %v", r)
		}
	}()

	handler(w, req)
}

type writeFailingResponseWriter struct {
	http.ResponseWriter
}

func (w *writeFailingResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("simulated write failure")
}
