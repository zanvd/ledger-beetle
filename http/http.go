package http

import (
	"encoding/json"
	"log"
	"net/http"
)

type Server struct{}

func newServer(as accountService, ts transferService) *Server {
	mux := http.NewServeMux()

	ah := newAccountHandler(as)
	mux.HandleFunc("POST /account", ah.Create)
	mux.HandleFunc("GET /account", ah.List)

	th := newTransferHandler(ts)
	mux.HandleFunc("POST /transfer", th.Create)
	mux.HandleFunc("GET /transfer", th.List)

	return &Server{}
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
