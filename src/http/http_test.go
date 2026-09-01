package http

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ledger-beetle/logging"
)

const reqIDLen = 16

func TestImportedUniformityErrs(t *testing.T) {
	tests := []struct {
		name     string
		imported []bool
		want     []int
	}{
		{name: "empty request", imported: nil},
		{name: "a single non-imported item", imported: []bool{false}},
		{name: "a single imported item", imported: []bool{true}},
		{name: "all non-imported", imported: []bool{false, false, false}},
		{name: "all imported", imported: []bool{true, true, true}},
		{name: "one imported among non-imported", imported: []bool{false, true, false}, want: []int{1}},
		{name: "one non-imported among imported", imported: []bool{true, false, true}, want: []int{1}},
		{name: "several disagree", imported: []bool{false, true, false, true, true}, want: []int{1, 3, 4}},
		{name: "the first item sets the expectation", imported: []bool{true, false, false}, want: []int{1, 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := importedUniformityErrs(len(tt.imported), func(i int) bool { return tt.imported[i] })

			if tt.want == nil {
				if got != nil {
					t.Fatalf("expected no validation errors, got %+v", got)
				}
				return
			}

			gotIndexes := make([]int, 0, len(got))
			for _, vErr := range got {
				if vErr.Field != "flags.imported" {
					t.Errorf("got field %q, want \"flags.imported\"", vErr.Field)
				}
				if vErr.Key != "mixed_imported_batch" {
					t.Errorf("got key %q, want \"mixed_imported_batch\"", vErr.Key)
				}
				gotIndexes = append(gotIndexes, vErr.Index)
			}
			if len(gotIndexes) != len(tt.want) {
				t.Fatalf("got indexes %v, want %v", gotIndexes, tt.want)
			}
			for i := range tt.want {
				if gotIndexes[i] != tt.want[i] {
					t.Fatalf("got indexes %v, want %v", gotIndexes, tt.want)
				}
			}
		})
	}
}

func TestGenerateReqID(t *testing.T) {
	const n = 1000

	seen := make(map[string]struct{}, n)
	zeros := 0

	for range n {
		id := generateReqID()

		if len(id) != reqIDLen {
			t.Fatalf("expected a %d character ID, got %d (%q)", reqIDLen, len(id), id)
		}
		if _, err := hex.DecodeString(id); err != nil {
			t.Fatalf("ID %q is not valid hex: %v", id, err)
		}
		if id == strings.Repeat("0", reqIDLen) {
			zeros++
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate request ID %q within %d calls", id, n)
		}
		seen[id] = struct{}{}
	}

	// The regression this guards: a broken entropy source used to leave the
	// ID buffer untouched, so every request got the same all-zero ID.
	if zeros == n {
		t.Errorf("every one of the %d IDs was all zeros", n)
	}
	if len(seen) != n {
		t.Errorf("expected %d unique IDs, got %d", n, len(seen))
	}
}

func TestReqLogger_SetsRequestIDHeaderAndContextLogger(t *testing.T) {
	base := slog.New(slog.NewTextHandler(io.Discard, nil))

	var gotCtxLogger *slog.Logger
	called := false
	next := func(w http.ResponseWriter, r *http.Request) {
		called = true
		gotCtxLogger = logging.LoggerFromContext(r.Context())
	}

	handler := reqLogger(base, next)
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if !called {
		t.Fatal("expected the next handler to be invoked")
	}

	id := rec.Header().Get("X-Request-ID")
	if len(id) != reqIDLen {
		t.Errorf("expected a %d character X-Request-ID, got %q", reqIDLen, id)
	}
	if _, err := hex.DecodeString(id); err != nil {
		t.Errorf("X-Request-ID %q is not valid hex: %v", id, err)
	}

	// The context logger must be the request-scoped one carrying the ID,
	// not the bare base logger and not slog's default.
	if gotCtxLogger == nil {
		t.Fatal("expected a logger in the request context")
	}
	if gotCtxLogger == base {
		t.Error("expected the context logger to be decorated with request attributes")
	}
	if gotCtxLogger == slog.Default() {
		t.Error("expected the context logger to come from reqLogger, not slog.Default()")
	}
}

func TestReqLogger_UsesDistinctIDPerRequest(t *testing.T) {
	base := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := reqLogger(base, func(w http.ResponseWriter, r *http.Request) {})

	first := httptest.NewRecorder()
	handler(first, httptest.NewRequest(http.MethodGet, "/", nil))
	second := httptest.NewRecorder()
	handler(second, httptest.NewRequest(http.MethodGet, "/", nil))

	if a, b := first.Header().Get("X-Request-ID"), second.Header().Get("X-Request-ID"); a == b {
		t.Errorf("expected distinct request IDs across requests, both were %q", a)
	}
}

func TestShutdownGuard_BlocksWhenShuttingDown(t *testing.T) {
	s := &Server{}
	s.shuttingDown.Store(true)

	called := false
	next := func(r *http.Request) (*response[string], error) {
		called = true
		return &response[string]{Code: http.StatusOK, Data: "ok"}, nil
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

	want := &response[string]{Code: http.StatusOK, Data: "ok"}
	next := func(r *http.Request) (*response[string], error) {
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

	next := func(r *http.Request) (*response[string], error) {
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
	next := func(r *http.Request) (*response[string], error) {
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

func TestJSONMiddleware_ValidationError(t *testing.T) {
	next := func(r *http.Request) (*response[string], error) {
		return nil, newHandlerValidationError("validation_error", "failed to validate request", []validationErr{
			{Index: 2, Field: "amount", Key: "invalid_amount", Msg: "Amount should be a base 10 unsigned integer."},
		})
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected status %d, got %d", http.StatusUnprocessableEntity, rec.Code)
	}

	want := `{"key":"validation_error","message":"failed to validate request",` +
		`"validation_errors":[{"index":2,"field":"amount","key":"invalid_amount",` +
		`"message":"Amount should be a base 10 unsigned integer."}]}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body mismatch:\n got %s\nwant %s", got, want)
	}
}

func TestJSONMiddleware_NoValidationErrors(t *testing.T) {
	next := func(r *http.Request) (*response[string], error) {
		return nil, newHandlerError(http.StatusBadRequest, "invalid_request", "invalid request")
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	want := `{"key":"invalid_request","message":"invalid request","validation_errors":null}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body mismatch:\n got %s\nwant %s", got, want)
	}
}

func TestJSONMiddleware_GenericError(t *testing.T) {
	next := func(r *http.Request) (*response[string], error) {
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

	next := func(r *http.Request) (*response[payload], error) {
		return &response[payload]{Code: http.StatusCreated, Data: payload{Name: "alice"}}, nil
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

	var body response[payload]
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
	next := func(r *http.Request) (*response[string], error) {
		return &response[string]{Code: http.StatusOK, Data: "ok"}, nil
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	w := &writeFailingResponseWriter{ResponseWriter: rec}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("unexpected panic: %v", r)
		}
	}()

	handler(w, req)

	// The body could not be transmitted, but the status line was already
	// committed: it must stay what the handler asked for, and no fallback
	// error text may be appended to the truncated body.
	if rec.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	if body := rec.Body.String(); body != "" {
		t.Errorf("expected empty body after write failure, got %q", body)
	}
}

func TestJSONMiddleware_HandlerError_WriteFailure(t *testing.T) {
	next := func(r *http.Request) (*response[string], error) {
		return nil, newHandlerError(http.StatusNotFound, "not_found", "user not found")
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	w := &writeFailingResponseWriter{ResponseWriter: rec}

	handler(w, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected status %d, got %d", http.StatusNotFound, rec.Code)
	}
	if body := rec.Body.String(); body != "" {
		t.Errorf("expected empty body after write failure, got %q", body)
	}
}

// TestJSONMiddleware_Success_MarshalFailure covers the case the buffering
// exists for: the payload cannot be serialized at all. Since nothing has been
// written yet, the client must get a clean 500 rather than the handler's
// status code with a truncated body.
func TestJSONMiddleware_Success_MarshalFailure(t *testing.T) {
	next := func(r *http.Request) (*response[unmarshalablePayload], error) {
		return &response[unmarshalablePayload]{Code: http.StatusCreated}, nil
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("expected status %d, got %d", http.StatusInternalServerError, rec.Code)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != encodeFailedMsg {
		t.Errorf("expected body %q, got %q", encodeFailedMsg, body)
	}
	// The internal error detail belongs in the log, not on the wire.
	if strings.Contains(rec.Body.String(), marshalFailureMsg) {
		t.Errorf("response body leaked internal error detail: %q", rec.Body.String())
	}
	// A partially encoded payload must never reach the client.
	if strings.Contains(rec.Body.String(), "{") {
		t.Errorf("expected no partial JSON in body, got %q", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); strings.Contains(ct, "application/json") {
		t.Errorf("expected non-JSON Content-Type for the fallback error, got %q", ct)
	}
}

// TestJSONMiddleware_Success_PartialWriteFailure reproduces the symptom the
// fix targets: a body that fails partway through transmission. Previously the
// encoder wrote directly to w, so the fallback http.Error appended its
// plain-text message to the half-written JSON (its WriteHeader being a no-op).
// The client must now be left with a truncated body and nothing appended.
func TestJSONMiddleware_Success_PartialWriteFailure(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	next := func(r *http.Request) (*response[payload], error) {
		return &response[payload]{Code: http.StatusOK, Data: payload{Name: "alice"}}, nil
	}

	handler := jsonMiddleware(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	w := &partialWriteResponseWriter{ResponseWriter: rec, remaining: 5}

	handler(w, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	body := rec.Body.String()
	if len(body) != 5 {
		t.Errorf("expected exactly the 5 transmitted bytes, got %q", body)
	}
	if strings.Contains(body, partialWriteMsg) || strings.Contains(body, encodeFailedMsg) {
		t.Errorf("fallback error text was appended to a partially written body: %q", body)
	}
}

func TestPutBuf_DropsOversizedBuffers(t *testing.T) {
	buf := getBuf()
	buf.Grow(maxPooledBufSize + 1)
	putBuf(buf)

	if got := getBuf(); got == buf {
		t.Error("expected an oversized buffer not to be returned to the pool")
	}
}

const marshalFailureMsg = "simulated marshal failure"

type unmarshalablePayload struct{}

func (unmarshalablePayload) MarshalJSON() ([]byte, error) {
	return nil, errors.New(marshalFailureMsg)
}

const partialWriteMsg = "simulated partial write failure"

// partialWriteResponseWriter accepts remaining bytes of the first write and
// then reports a failure — the shape of a connection dying mid-body. Any
// later write is deliberately allowed to succeed so that a fallback attempt
// to write an error after the body is already committed shows up in the
// recorded body instead of being silently swallowed.
type partialWriteResponseWriter struct {
	http.ResponseWriter
	remaining int
	failed    bool
}

func (w *partialWriteResponseWriter) Write(p []byte) (int, error) {
	if w.failed {
		return w.ResponseWriter.Write(p)
	}
	w.failed = true
	if len(p) > w.remaining {
		p = p[:w.remaining]
	}
	n, err := w.ResponseWriter.Write(p)
	if err != nil {
		return n, err
	}
	return n, errors.New(partialWriteMsg)
}

type writeFailingResponseWriter struct {
	http.ResponseWriter
}

func (w *writeFailingResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("simulated write failure")
}
