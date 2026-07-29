package http

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strings"

	"ledger-beetle/logging"
	"ledger-beetle/transfer"
)

type Transfer struct {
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

func newTransferFromService(t transfer.Transfer) Transfer {
	return Transfer{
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

func (r CreateTransferRequest) parse() (*transfer.Transfer, []validationErr) {
	var vErr *validationErr
	var vErrs []validationErr
	var debAccID *big.Int
	if r.DebitAccountID != nil {
		debAccID, vErr = parseStrToBigInt(*r.DebitAccountID, "debit_account_id", "Debit account ID")
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}
	var credAccID *big.Int
	if r.CreditAccountID != nil {
		credAccID, vErr = parseStrToBigInt(*r.CreditAccountID, "credit_account_id", "Credit account ID")
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}
	var amount *big.Int
	if r.Amount != nil {
		amount, vErr = parseStrToBigInt(*r.Amount, "amount", "Amount")
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}
	var pendingID *big.Int
	if r.PendingID != nil {
		pendingID, vErr = parseStrToBigInt(*r.PendingID, "pending_id", "Pending ID")
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}
	var ud128 *big.Int
	if r.UserData128 != nil {
		ud128, vErr = parseStrToBigInt(*r.UserData128, "user_data_128", "User data 128")
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}
	return &transfer.Transfer{
		DebitAccountID:  debAccID,
		CreditAccountID: credAccID,
		Amount:          amount,
		PendingID:       pendingID,
		UserData128:     ud128,
		UserData64:      derefOr(r.UserData64, uint64(0)),
		UserData32:      derefOr(r.UserData32, uint32(0)),
		Timeout:         derefOr(r.Timeout, uint32(0)),
		Ledger:          derefOr(r.Ledger, uint32(0)),
		Code:            derefOr(r.Code, uint16(0)),
		Timestamp:       derefOr(r.Timestamp, uint64(0)),
	}, vErrs
}

type CreateTransferResponse struct {
	Created []Transfer      `json:"created"`
	Failed  []CreateFailure `json:"failed"`
}

func (h *transferHandler) Create(r *http.Request) (*response[CreateTransferResponse], error) {
	logger := logging.LoggerFromContext(r.Context())

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []CreateTransferRequest
	if err := dec.Decode(&req); err != nil {
		logger.WarnContext(r.Context(), "error decoding body", "error", err)
		return nil, newHandlerError(http.StatusBadRequest, "invalid_request", "invalid request")
	}

	var validErrs [][]validationErr
	transfers := make([]transfer.Transfer, 0, len(req))
	for i := range req {
		if t, vErrs := req[i].parse(); vErrs != nil {
			logger.WarnContext(r.Context(), "error parsing transfer", "index", i, "error", vErrs)
			validErrs = append(validErrs, vErrs)
		} else {
			transfers = append(transfers, *t)
		}
	}
	if validErrs != nil {
		return nil, newHandlerValidationError("validation_error", "failed to validate request", validErrs...)
	}

	res, err := h.transferService.Create(r.Context(), transfers)
	if err != nil {
		logger.ErrorContext(r.Context(), "error creating transfers", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error creating transfers")
	}

	resp := CreateTransferResponse{
		Created: make([]Transfer, 0, len(res.Created)),
		Failed:  make([]CreateFailure, 0, len(res.Failed)),
	}
	for i := range res.Created {
		resp.Created = append(resp.Created, newTransferFromService(res.Created[i]))
	}
	for i := range res.Failed {
		resp.Failed = append(resp.Failed, CreateFailure{
			Index:   res.Failed[i].Index,
			Key:     res.Failed[i].Key,
			Message: res.Failed[i].Msg,
		})
	}

	return &response[CreateTransferResponse]{
		Code: http.StatusCreated,
		Data: resp,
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

func (h *transferHandler) List(r *http.Request) (*response[[]ListTransferResponse], error) {
	logger := logging.LoggerFromContext(r.Context())

	rawId := strings.TrimSpace(r.URL.Query().Get("id"))
	parts := strings.Split(rawId, ",")

	ids := make([]*big.Int, 0, len(parts))
	for _, p := range parts {
		if idStr := strings.TrimSpace(p); idStr != "" {
			id, ok := new(big.Int).SetString(idStr, 10)
			if !ok {
				logger.WarnContext(r.Context(), "invalid id", "id", idStr)
				return nil, newHandlerError(
					http.StatusBadRequest,
					"invalid_id",
					fmt.Sprintf("invalid id: %q", idStr),
				)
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

	return &response[[]ListTransferResponse]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type transferService interface {
	Create(context.Context, []transfer.Transfer) (transfer.CreateResult, error)
	List(context.Context, []*big.Int) ([]transfer.Transfer, error)
}
