package http

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"strings"

	"ledger-beetle/logging"
	"ledger-beetle/transfer"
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

func (h *transferHandler) Create(r *http.Request) (*Response[[]CreateTransferResponse], error) {
	logger := logging.LoggerFromContext(r.Context())

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []CreateTransferRequest
	if err := dec.Decode(&req); err != nil {
		logger.WarnContext(r.Context(), "error decoding body", "error", err)
		return nil, newHandlerError(http.StatusBadRequest, "invalid_request", "invalid request")
	}

	transfers := make([]transfer.Transfer, 0, len(req))
	for i := range req {
		t, err := parseCreateReqToTransfer(r.Context(), req[i])
		if err != nil {
			return nil, err
		}
		transfers = append(transfers, *t)
	}
	transfers, err := h.transferService.Create(r.Context(), transfers)
	if err != nil {
		logger.ErrorContext(r.Context(), "error creating transfers", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error creating transfers")
	}

	resp := make([]CreateTransferResponse, len(transfers))
	for i := range transfers {
		resp[i] = toCreateTransferResponse(transfers[i])
	}

	return &Response[[]CreateTransferResponse]{
		Code: http.StatusCreated,
		Data: resp,
	}, nil
}

func parseCreateReqToTransfer(ctx context.Context, r CreateTransferRequest) (*transfer.Transfer, error) {
	logger := logging.LoggerFromContext(ctx)

	var debAccID *big.Int
	if r.DebitAccountID != nil {
		var ok bool
		if debAccID, ok = new(big.Int).SetString(*r.DebitAccountID, 10); !ok {
			logger.WarnContext(ctx, "invalid debit_account_id", "debit_account_id", r.DebitAccountID)
			return nil, newHandlerError(http.StatusUnprocessableEntity, "invalid_debit_account_id", "invalid debit_account_id")
		}
	}
	var credAccID *big.Int
	if r.CreditAccountID != nil {
		var ok bool
		if credAccID, ok = new(big.Int).SetString(*r.CreditAccountID, 10); !ok {
			logger.WarnContext(ctx, "invalid credit_account_id", "credit_account_id", r.CreditAccountID)
			return nil, newHandlerError(http.StatusUnprocessableEntity, "invalid_credit_account_id", "invalid credit_account_id")
		}
	}
	var amount *big.Int
	if r.Amount != nil {
		var ok bool
		if amount, ok = new(big.Int).SetString(*r.Amount, 10); !ok {
			logger.WarnContext(ctx, "invalid amount", "amount", r.Amount)
			return nil, newHandlerError(http.StatusUnprocessableEntity, "invalid_amount", "invalid amount")
		}
	}
	var pendingID *big.Int
	if r.PendingID != nil {
		var ok bool
		if pendingID, ok = new(big.Int).SetString(*r.PendingID, 10); !ok {
			logger.WarnContext(ctx, "invalid pending_id", "pending_id", r.PendingID)
			return nil, newHandlerError(http.StatusUnprocessableEntity, "invalid_pending_id", "invalid pending_id")
		}
	}
	var ud128 *big.Int
	if r.UserData128 != nil {
		var ok bool
		if ud128, ok = new(big.Int).SetString(*r.UserData128, 10); !ok {
			logger.WarnContext(ctx, "invalid user_data_128", "user_data_128", r.UserData128)
			return nil, newHandlerError(http.StatusUnprocessableEntity, "invalid_user_data_128", "invalid user_data_128")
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
	}, nil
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

func (h *transferHandler) List(r *http.Request) (*Response[[]ListTransferResponse], error) {
	logger := logging.LoggerFromContext(r.Context())

	rawId := strings.TrimSpace(r.URL.Query().Get("id"))
	parts := strings.Split(rawId, ",")

	ids := make([]*big.Int, 0, len(parts))
	for _, p := range parts {
		if idStr := strings.TrimSpace(p); idStr != "" {
			id, ok := new(big.Int).SetString(idStr, 10)
			if !ok {
				logger.WarnContext(r.Context(), "invalid id", "id", idStr)
				return nil, newHandlerError(http.StatusBadRequest, "invalid_id", "invalid id")
			}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		logger.WarnContext(r.Context(), "no ID provided")
		return nil, newHandlerError(http.StatusBadRequest, "missing_id", "no ID provided")
	}

	transfers, err := h.transferService.List(r.Context(), ids)
	if err != nil {
		logger.ErrorContext(r.Context(), "error listing transfers", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error listing transfers")
	}

	resp := make([]ListTransferResponse, 0, len(transfers))
	for _, t := range transfers {
		resp = append(resp, toListTransferResponse(t))
	}

	return &Response[[]ListTransferResponse]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type transferService interface {
	Create(context.Context, []transfer.Transfer) ([]transfer.Transfer, error)
	List(context.Context, []*big.Int) ([]transfer.Transfer, error)
}
