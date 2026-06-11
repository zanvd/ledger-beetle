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
	mux.HandleFunc("POST /account", s.shutdownGuard(ah.Create))
	mux.HandleFunc("GET /account", s.shutdownGuard(ah.List))

	th := newTransferHandler(ts)
	mux.HandleFunc("POST /transfer", s.shutdownGuard(th.Create))
	mux.HandleFunc("GET /transfer", s.shutdownGuard(th.List))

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

func (s *Server) shutdownGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.shuttingDown.Load() {
			writeError(w, http.StatusServiceUnavailable, "server_shut_down", "server is shutting down")
			return
		}
		next(w, r)
	}
}

type errorBody struct {
	Key   string `json:"key"`
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, key string, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(errorBody{
		Key:   key,
		Error: msg,
		// TODO: Add validation object
	}); err != nil {
		log.Printf("failed to write response: %v", err)
	}
}
