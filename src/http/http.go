package http

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"ledger-beetle/logging"
)

type ServerTimeouts struct {
	// Shutdown bounds how long Run waits for in-flight requests to finish
	// once ctx is canceled before giving up.
	Shutdown time.Duration
	// ReadHeader, Read, Write and Idle map directly to the identically
	// named http.Server fields; see https://pkg.go.dev/net/http#Server.
	ReadHeader time.Duration
	Read       time.Duration
	Write      time.Duration
	Idle       time.Duration
}

type Server struct {
	Mux          *http.ServeMux
	logger       *slog.Logger
	address      string
	timeouts     ServerTimeouts
	shuttingDown atomic.Bool
}

func NewServer(l *slog.Logger, as accountService, ts transferService, address string, timeouts ServerTimeouts) *Server {
	mux := http.NewServeMux()
	s := &Server{
		Mux:      mux,
		logger:   l,
		address:  address,
		timeouts: timeouts,
	}

	ah := newAccountHandler(as)
	mux.HandleFunc("POST /account", reqLogger(s.logger, jsonMiddleware(shutdownGuard(s, ah.Create))))
	mux.HandleFunc("GET /account", reqLogger(s.logger, jsonMiddleware(shutdownGuard(s, ah.List))))
	mux.HandleFunc("GET /account/query", reqLogger(s.logger, jsonMiddleware(shutdownGuard(s, ah.Query))))
	mux.HandleFunc("GET /account/{id}/balance", reqLogger(s.logger, jsonMiddleware(shutdownGuard(s, ah.ListBalances))))

	th := newTransferHandler(ts)
	mux.HandleFunc("POST /transfer", reqLogger(s.logger, jsonMiddleware(shutdownGuard(s, th.Create))))
	mux.HandleFunc("GET /transfer", reqLogger(s.logger, jsonMiddleware(shutdownGuard(s, th.List))))
	mux.HandleFunc("GET /transfer/query", reqLogger(s.logger, jsonMiddleware(shutdownGuard(s, th.Query))))
	// Implemented where the common models are, instead of matching the URL path.
	mux.HandleFunc("GET /account/{id}/transfer", reqLogger(s.logger, jsonMiddleware(shutdownGuard(s, th.ListByAccount))))

	return s
}

func (s *Server) Run(ctx context.Context) error {
	httpSrv := &http.Server{
		Addr:              s.address,
		Handler:           s.Mux,
		ReadHeaderTimeout: s.timeouts.ReadHeader,
		ReadTimeout:       s.timeouts.Read,
		WriteTimeout:      s.timeouts.Write,
		IdleTimeout:       s.timeouts.Idle,
	}

	serveErr := make(chan error, 1)
	go func() {
		s.logger.InfoContext(ctx, "starting HTTP server", "port", httpSrv.Addr)
		serveErr <- httpSrv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP server error: %w", err)
		}
	case <-ctx.Done():
		s.shuttingDown.Store(true)
		shutCtx, cancel := context.WithTimeout(context.Background(), s.timeouts.Shutdown)
		defer cancel()

		s.logger.InfoContext(ctx, "shutting down HTTP server")
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			if closeErr := httpSrv.Close(); closeErr != nil {
				return fmt.Errorf("failed to force close HTTP server: %w", errors.Join(err, closeErr))
			}
			return fmt.Errorf("failed to gracefully shutdown HTTP server, force closed it: %w", err)
		}
		s.logger.InfoContext(ctx, "HTTP server shut down")
	}

	return nil
}

func shutdownGuard[T any](s *Server, next jsonHandlerFunc[T]) jsonHandlerFunc[T] {
	return func(r *http.Request) (*response[T], error) {
		if s.shuttingDown.Load() {
			return nil, newHandlerError(http.StatusServiceUnavailable, "server_shut_down", "server is shutting down")
		}
		return next(r)
	}
}

func generateReqID() string {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], rand.Uint64())

	var id [16]byte
	hex.Encode(id[:], b[:])
	return string(id[:])
}

func reqLogger(l *slog.Logger, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reqID := generateReqID()
		reqLog := l.With("request_id", reqID, "method", r.Method, "path", r.URL.Path)
		w.Header().Set("X-Request-ID", reqID)

		next(w, r.WithContext(logging.CtxWithLogger(r.Context(), reqLog)))
	}
}

type jsonHandlerFunc[T any] func(r *http.Request) (*response[T], error)

// maxPooledBufSize caps the capacity of a buffer we are willing to keep
// between requests. A single oversized response would otherwise pin its
// whole backing array in the pool for the lifetime of the process.
const maxPooledBufSize = 128 << 10

var bufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

func getBuf() *bytes.Buffer {
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func putBuf(buf *bytes.Buffer) {
	if buf.Cap() > maxPooledBufSize {
		return
	}
	bufPool.Put(buf)
}

// encodeFailedMsg is what a client sees when we cannot serialize a response.
// The underlying error is internal detail and only goes to the log.
const encodeFailedMsg = "failed to encode response"

func jsonMiddleware[T any](next jsonHandlerFunc[T]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		logger := logging.LoggerFromContext(r.Context())

		res, err := next(r)

		// Encode into a buffer before touching w. A status code cannot be
		// changed once written, so encoding has to be given the chance to
		// fail while a clean error response is still possible.
		buf := getBuf()
		defer putBuf(buf)

		if err != nil {
			var he *handlerError
			if errors.As(err, &he) {
				encErr := json.NewEncoder(buf).Encode(errorBody{
					Key:              he.key,
					Msg:              he.msg,
					ValidationErrors: he.validationErrors,
				})
				if encErr != nil {
					logger.ErrorContext(r.Context(), "failed to encode error response", "error", encErr)
					http.Error(w, encodeFailedMsg, http.StatusInternalServerError)
					return
				}

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(he.code)
				if _, wErr := w.Write(buf.Bytes()); wErr != nil {
					// The status and part of the body are already on the
					// wire; nothing is left to do but record it.
					logger.ErrorContext(r.Context(), "failed to write error response", "error", wErr)
					return
				}
				logger.WarnContext(r.Context(), "handled error response", "code", he.code, "key", he.key)
				return
			}
			logger.ErrorContext(r.Context(), "unhandled error", "error", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if encErr := json.NewEncoder(buf).Encode(res); encErr != nil {
			logger.ErrorContext(r.Context(), "failed to encode response", "error", encErr)
			http.Error(w, encodeFailedMsg, http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.Code)
		if _, wErr := w.Write(buf.Bytes()); wErr != nil {
			logger.ErrorContext(r.Context(), "failed to write response", "error", wErr)
			return
		}
		logger.DebugContext(r.Context(), "handled response", "code", res.Code)
	}
}

type CreateFailure struct {
	Index   int    `json:"index"`
	Key     string `json:"key"`
	Message string `json:"message"`
}

// CreateExisting marks one item of a create request that the ledger reported
// as already existing with exactly the fields submitted — a retry of a create
// whose response was lost, rather than a failure. Index is the item's position
// in the request; CreatedIndex is its position in the response's "created" list.
type CreateExisting struct {
	Index        int `json:"index"`
	CreatedIndex int `json:"created_index"`
}

type response[T any] struct {
	Code int `json:"code"`
	Data T   `json:"data"`
}

type handlerError struct {
	code             int
	key              string
	msg              string
	validationErrors []validationErr
}

func newHandlerError(code int, key string, msg string) *handlerError {
	return &handlerError{
		code: code,
		key:  key,
		msg:  msg,
	}
}

func newHandlerValidationError(key string, msg string, vErrs []validationErr) *handlerError {
	return &handlerError{
		code:             http.StatusUnprocessableEntity,
		key:              key,
		msg:              msg,
		validationErrors: vErrs,
	}
}

func (e handlerError) Error() string {
	return fmt.Sprintf("%s: %s", e.key, e.msg)
}

type errorBody struct {
	Key              string          `json:"key"`
	Msg              string          `json:"message"`
	ValidationErrors []validationErr `json:"validation_errors"`
}

// validationErr describes a single field failing validation. Index
// identifies which item of a batch request (e.g. []CreateAccountReq) it
// belongs to, so a client can attribute the error to the right item even
// when other items in the same batch are valid.
type validationErr struct {
	Index int    `json:"index"`
	Field string `json:"field"`
	Key   string `json:"key"`
	Msg   string `json:"message"`
}

// importedUniformityErrs reports a validation error for every item of a create
// request whose "imported" flag disagrees with the first item's.
//
// TigerBeetle requires every event in a single create_accounts/create_transfers
// call to agree on that flag, and rejects a mixed batch per item with
// imported_event_expected/imported_event_not_expected. A request larger than
// one TigerBeetle batch is split into several here (see chunk.Plan) on
// boundaries the caller cannot see, so leaving a mixed request to the ledger
// would make which items fail depend on where that split happened to land.
// Refusing it up front keeps the failure deterministic and names every
// offending index instead.
//
// A uniform request costs one pass and no allocation.
func importedUniformityErrs(n int, imported func(i int) bool) []validationErr {
	if n < 2 {
		return nil
	}

	first := imported(0)
	var vErrs []validationErr
	for i := 1; i < n; i++ {
		if imported(i) == first {
			continue
		}
		vErrs = append(vErrs, validationErr{
			Index: i,
			Field: "flags.imported",
			Key:   "mixed_imported_batch",
			Msg:   "Every item of a create request must either all set the imported flag or all leave it unset.",
		})
	}
	return vErrs
}
