package http

import (
	"encoding/json"
	"ledger-beetle/transfer"
	"log"
	"math/big"
	"net/http"
	"strings"
)

type transferHandler struct {
	transferService transferService
}

func newTransferHandler(ts transferService) *transferHandler {
	return &transferHandler{
		transferService: ts,
	}
}

type CreateTransferRequest struct {
	DebitAccountID  *string `json:"debit_account_id,omitempty"`
	CreditAccountID *string `json:"credit_account_id,omitempty"`
	Amount          *string `json:"amount,omitempty"`
	PendingID       *string `json:"pending_id,omitempty"`
	UserData128     *string `json:"user_data_128,omitempty"`
	UserData64      *uint64 `json:"user_data_64,omitempty"`
	UserData32      *uint32 `json:"user_data_32,omitempty"`
	Timeout         *uint32 `json:"timeout,omitempty"`
	Ledger          *uint32 `json:"ledger,omitempty"`
	Code            *uint16 `json:"code,omitempty"`
	Timestamp       *uint64 `json:"timestamp,omitempty"`
}

type CreateTransferResponse struct {
	ID              string `json:"id"`
	DebitAccountID  string `json:"debit_account_id"`
	CreditAccountID string `json:"credit_account_id"`
	Amount          string `json:"amount"`
	PendingID       string `json:"pending_id"`
	UserData128     string `json:"user_data_128"`
	UserData64      uint64 `json:"user_data_64"`
	UserData32      uint32 `json:"user_data_32"`
	Timeout         uint32 `json:"timeout"`
	Ledger          uint32 `json:"ledger"`
	Code            uint16 `json:"code"`
	Flags           uint16 `json:"flags"`
	Timestamp       uint64 `json:"timestamp"`
}

func toCreateTransferResponse(t transfer.Transfer) CreateTransferResponse {
	return CreateTransferResponse{
		ID:              t.ID.String(),
		DebitAccountID:  t.DebitAccountID.String(),
		CreditAccountID: t.CreditAccountID.String(),
		Amount:          t.Amount.String(),
		PendingID:       t.PendingID.String(),
		UserData128:     t.UserData128.String(),
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

func (h *transferHandler) Create(w http.ResponseWriter, r *http.Request) {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []CreateTransferRequest
	if err := dec.Decode(&req); err != nil {
		log.Printf("error decoding body: %v", err)
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}

	transfers := make([]transfer.Transfer, 0, len(req))
	for i := range req {
		if t := parseCreateReqToTransfer(req[i], w); t != nil {
			transfers = append(transfers, *t)
		} else {
			return
		}
	}
	transfers, err := h.transferService.Create(transfers)
	if err != nil {
		log.Printf("error creating transfers: %v", err)
		writeError(w, http.StatusInternalServerError, "server_error", "error creating transfers")
		return
	}

	resp := make([]CreateTransferResponse, len(transfers))
	for i := range transfers {
		resp[i] = toCreateTransferResponse(transfers[i])
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("error encoding response: %v", err)
		writeError(w, http.StatusInternalServerError, "server_error", "error encoding response")
		return
	}
}

func parseCreateReqToTransfer(r CreateTransferRequest, w http.ResponseWriter) *transfer.Transfer {
	var debAccID *big.Int
	if r.DebitAccountID != nil {
		var ok bool
		if debAccID, ok = new(big.Int).SetString(*r.DebitAccountID, 10); !ok {
			log.Printf("invalid debit_account_id: %v", r.DebitAccountID)
			writeError(w, http.StatusUnprocessableEntity, "invalid_debit_account_id", "invalid debit_account_id")
			return nil
		}
	}
	var credAccID *big.Int
	if r.CreditAccountID != nil {
		var ok bool
		if credAccID, ok = new(big.Int).SetString(*r.CreditAccountID, 10); !ok {
			log.Printf("invalid credit_account_id: %v", r.CreditAccountID)
			writeError(w, http.StatusUnprocessableEntity, "invalid_credit_account_id", "invalid credit_account_id")
			return nil
		}
	}
	var amount *big.Int
	if r.Amount != nil {
		var ok bool
		if amount, ok = new(big.Int).SetString(*r.Amount, 10); !ok {
			log.Printf("invalid amount: %v", r.Amount)
			writeError(w, http.StatusUnprocessableEntity, "invalid_amount", "invalid amount")
			return nil
		}
	}
	var pendingID *big.Int
	if r.PendingID != nil {
		var ok bool
		if pendingID, ok = new(big.Int).SetString(*r.PendingID, 10); !ok {
			log.Printf("invalid pending_id: %v", r.PendingID)
			writeError(w, http.StatusUnprocessableEntity, "invalid_pending_id", "invalid pending_id")
			return nil
		}
	}
	var ud128 *big.Int
	if r.UserData128 != nil {
		var ok bool
		if ud128, ok = new(big.Int).SetString(*r.UserData128, 10); !ok {
			log.Printf("invalid user_data_128: %v", r.UserData128)
			writeError(w, http.StatusUnprocessableEntity, "invalid_user_data_128", "invalid user_data_128")
			return nil
		}
	}
	ud64 := uint64(0)
	if r.UserData64 != nil {
		ud64 = *r.UserData64
	}
	ud32 := uint32(0)
	if r.UserData32 != nil {
		ud32 = *r.UserData32
	}
	timeout := uint32(0)
	if r.Timeout != nil {
		timeout = *r.Timeout
	}
	ledger := uint32(0)
	if r.Ledger != nil {
		ledger = *r.Ledger
	}
	code := uint16(0)
	if r.Code != nil {
		code = *r.Code
	}
	timestamp := uint64(0)
	if r.Timestamp != nil {
		timestamp = *r.Timestamp
	}
	return &transfer.Transfer{
		DebitAccountID:  debAccID,
		CreditAccountID: credAccID,
		Amount:          amount,
		PendingID:       pendingID,
		UserData128:     ud128,
		UserData64:      ud64,
		UserData32:      ud32,
		Timeout:         timeout,
		Ledger:          ledger,
		Code:            code,
		Timestamp:       timestamp,
	}
}

type ListTransferResponse struct {
	ID              string `json:"id"`
	DebitAccountID  string `json:"debit_account_id"`
	CreditAccountID string `json:"credit_account_id"`
	Amount          string `json:"amount"`
	PendingID       string `json:"pending_id"`
	UserData128     string `json:"user_data_128"`
	UserData64      uint64 `json:"user_data_64"`
	UserData32      uint32 `json:"user_data_32"`
	Timeout         uint32 `json:"timeout"`
	Ledger          uint32 `json:"ledger"`
	Code            uint16 `json:"code"`
	Flags           uint16 `json:"flags"`
	Timestamp       uint64 `json:"timestamp"`
}

func toListTransferResponse(t transfer.Transfer) ListTransferResponse {
	return ListTransferResponse{
		ID:              t.ID.String(),
		DebitAccountID:  t.DebitAccountID.String(),
		CreditAccountID: t.CreditAccountID.String(),
		Amount:          t.Amount.String(),
		PendingID:       t.PendingID.String(),
		UserData128:     t.UserData128.String(),
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

func (h *transferHandler) List(w http.ResponseWriter, r *http.Request) {
	rawId := strings.TrimSpace(r.URL.Query().Get("id"))
	parts := strings.Split(rawId, ",")

	ids := make([]*big.Int, 0, len(parts))
	for _, p := range parts {
		if idStr := strings.TrimSpace(p); idStr != "" {
			id, ok := new(big.Int).SetString(idStr, 10)
			if !ok {
				log.Printf("invalid id: %v", idStr)
				writeError(w, http.StatusBadRequest, "invalid_id", "invalid id")
				return
			}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		log.Println("no ID provided")
		writeError(w, http.StatusBadRequest, "invalid_id", "no ID provided")
		return
	}

	transfers, err := h.transferService.List(ids)
	if err != nil {
		log.Printf("error listing transfers: %v", err)
		writeError(w, http.StatusInternalServerError, "server_error", "error listing transfers")
		return
	}

	resp := make([]ListTransferResponse, 0, len(transfers))
	for _, t := range transfers {
		resp = append(resp, toListTransferResponse(t))
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("error encoding response: %v", err)
		writeError(w, http.StatusInternalServerError, "server_error", "error encoding response")
		return
	}
}

type transferService interface {
	Create([]transfer.Transfer) ([]transfer.Transfer, error)
	List([]*big.Int) ([]transfer.Transfer, error)
}
