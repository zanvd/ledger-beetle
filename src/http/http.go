package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

type Server struct {
	Mux          *http.ServeMux
	shuttingDown atomic.Bool
}

func NewServer(as accountService, ts transferService) *Server {
	mux := http.NewServeMux()
	s := &Server{
		Mux: mux,
	}

	ah := newAccountHandler(as)
	mux.HandleFunc("POST /account", jsonMiddleware(shutdownGuard(s, ah.Create)))
	mux.HandleFunc("GET /account", jsonMiddleware(shutdownGuard(s, ah.List)))

	th := newTransferHandler(ts)
	mux.HandleFunc("POST /transfer", jsonMiddleware(shutdownGuard(s, th.Create)))
	mux.HandleFunc("GET /transfer", jsonMiddleware(shutdownGuard(s, th.List)))

	return s
}

func (s *Server) Run() error {
	httpSrv := &http.Server{
		Addr:    ":8080",
		Handler: s.Mux,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Printf("starting HTTP server on port %s", httpSrv.Addr)
		serveErr <- httpSrv.ListenAndServe()
	}()

	sigint := make(chan os.Signal, 1)
	signal.Notify(sigint, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigint)

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP server error: %w", err)
		}
	case <-sigint:
		s.shuttingDown.Store(true)
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		log.Println("shutting down HTTP server")
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			if closeErr := httpSrv.Close(); closeErr != nil {
				return fmt.Errorf("failed to force close HTTP server: %w", errors.Join(err, closeErr))
			}
			return fmt.Errorf("failed to gracefully shutdown HTTP server, force closed it: %w", err)
		}
		log.Println("HTTP server shut down")
	}

	return nil
}

func shutdownGuard[T any](s *Server, next jsonHandlerFunc[T]) jsonHandlerFunc[T] {
	return func(r *http.Request) (*Response[T], error) {
		if s.shuttingDown.Load() {
			return nil, newHandlerError(http.StatusServiceUnavailable, "server_shut_down", "server is shutting down")
		}
		return next(r)
	}
}

type jsonHandlerFunc[T any] func(r *http.Request) (*Response[T], error)

func jsonMiddleware[T any](next jsonHandlerFunc[T]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res, err := next(r)
		if err != nil {
			var he *handlerError
			if errors.As(err, &he) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(he.code)
				encErr := json.NewEncoder(w).Encode(errorBody{
					Key: he.key,
					Msg: he.msg,
				})
				if encErr == nil {
					return
				}
				log.Printf("failed to encode error response: %v", encErr)
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.Code)
		if encErr := json.NewEncoder(w).Encode(res); encErr != nil {
			log.Printf("failed to encode response: %v", encErr)
			http.Error(w, encErr.Error(), http.StatusInternalServerError)
		}
	}
}

type Response[T any] struct {
	Code int `json:"code"`
	Data T   `json:"data"`
}

type handlerError struct {
	code int
	key  string
	msg  string
}

func newHandlerError(code int, key string, msg string) *handlerError {
	return &handlerError{
		code: code,
		key:  key,
		msg:  msg,
	}
}

func (e handlerError) Error() string {
	return fmt.Sprintf("%s: %s", e.key, e.msg)
}

type errorBody struct {
	Key string `json:"key"`
	Msg string `json:"message"`
	// TODO: Add validation object
}
