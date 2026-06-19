package http

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"strings"

	"ledger-beetle/account"
	"ledger-beetle/logging"
)

type accountHandler struct {
	accountService accountService
}

func newAccountHandler(as accountService) *accountHandler {
	return &accountHandler{
		accountService: as,
	}
}

type CreateAccountReq struct {
	UserData128 *string `json:"user_data_128,omitempty"`
	UserData64  *uint64 `json:"user_data_64,omitempty"`
	UserData32  *uint32 `json:"user_data_32,omitempty"`
	Ledger      uint32  `json:"ledger"`
	Code        uint16  `json:"code"`
}

type CreateAccountResponse struct {
	ID             string `json:"id"`
	DebitsPending  string `json:"debits_pending"`
	DebitsPosted   string `json:"debits_posted"`
	CreditsPending string `json:"credits_pending"`
	CreditsPosted  string `json:"credits_posted"`
	UserData128    string `json:"user_data_128"`
	UserData64     uint64 `json:"user_data_64"`
	UserData32     uint32 `json:"user_data_32"`
	Reserved       uint32 `json:"reserved"`
	Ledger         uint32 `json:"ledger"`
	Code           uint16 `json:"code"`
	Flags          uint16 `json:"flags"`
}

func toCrateAccountResponse(acc account.Account) CreateAccountResponse {
	return CreateAccountResponse{
		ID:             acc.ID.String(),
		DebitsPending:  acc.DebitsPending.String(),
		DebitsPosted:   acc.DebitsPosted.String(),
		CreditsPending: acc.CreditsPending.String(),
		CreditsPosted:  acc.CreditsPosted.String(),
		UserData128:    acc.UserData128.String(),
		UserData64:     acc.UserData64,
		UserData32:     acc.UserData32,
		Reserved:       acc.Reserved,
		Ledger:         acc.Ledger,
		Code:           acc.Code,
		Flags:          acc.Flags,
	}
}

func (h *accountHandler) Create(r *http.Request) (*Response[[]CreateAccountResponse], error) {
	logger := logging.LoggerFromContext(r.Context())

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []CreateAccountReq
	if err := dec.Decode(&req); err != nil {
		logger.WarnContext(r.Context(), "error decoding body", "error", err)
		return nil, newHandlerError(http.StatusBadRequest, "invalid_request", "invalid request")
	}

	accounts := make([]account.Account, 0, len(req))
	for i := range req {
		var ud128 *big.Int
		if req[i].UserData128 != nil {
			var ok bool
			if ud128, ok = new(big.Int).SetString(*req[i].UserData128, 10); !ok {
				logger.WarnContext(r.Context(), "invalid user_data_128", "user_data_128", req[i].UserData128)
				return nil, newHandlerError(http.StatusUnprocessableEntity, "invalid_user_data_128", "invalid user_data_128")
			}
		}
		ud64 := uint64(0)
		if req[i].UserData64 != nil {
			ud64 = *req[i].UserData64
		}
		ud32 := uint32(0)
		if req[i].UserData32 != nil {
			ud32 = *req[i].UserData32
		}
		accounts = append(accounts, account.Account{
			UserData128: ud128,
			UserData64:  ud64,
			UserData32:  ud32,
			Ledger:      req[i].Ledger,
			Code:        req[i].Code,
		})
	}

	accounts, err := h.accountService.Create(r.Context(), accounts)
	if err != nil {
		logger.ErrorContext(r.Context(), "error creating accounts", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error creating accounts")
	}

	resp := make([]CreateAccountResponse, len(accounts))
	for i := range accounts {
		resp[i] = toCrateAccountResponse(accounts[i])
	}

	return &Response[[]CreateAccountResponse]{
		Code: http.StatusCreated,
		Data: resp,
	}, nil
}

type ListAccountResponse struct {
	ID             string `json:"id"`
	DebitsPending  string `json:"debits_pending"`
	DebitsPosted   string `json:"debits_posted"`
	CreditsPending string `json:"credits_pending"`
	CreditsPosted  string `json:"credits_posted"`
	UserData128    string `json:"user_data_128"`
	UserData64     uint64 `json:"user_data_64"`
	UserData32     uint32 `json:"user_data_32"`
	Reserved       uint32 `json:"reserved"`
	Ledger         uint32 `json:"ledger"`
	Code           uint16 `json:"code"`
	Flags          uint16 `json:"flags"`
}

func toListAccountResponse(acc account.Account) ListAccountResponse {
	return ListAccountResponse{
		ID:             acc.ID.String(),
		DebitsPending:  acc.DebitsPending.String(),
		DebitsPosted:   acc.DebitsPosted.String(),
		CreditsPending: acc.CreditsPending.String(),
		CreditsPosted:  acc.CreditsPosted.String(),
		UserData128:    acc.UserData128.String(),
		UserData64:     acc.UserData64,
		UserData32:     acc.UserData32,
		Reserved:       acc.Reserved,
		Ledger:         acc.Ledger,
		Code:           acc.Code,
		Flags:          acc.Flags,
	}
}

func (h *accountHandler) List(r *http.Request) (*Response[[]ListAccountResponse], error) {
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

	accounts, err := h.accountService.List(r.Context(), ids)
	if err != nil {
		logger.ErrorContext(r.Context(), "error listing accounts", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error listing accounts")
	}

	resp := make([]ListAccountResponse, len(accounts))
	for i := range accounts {
		resp[i] = toListAccountResponse(accounts[i])
	}

	return &Response[[]ListAccountResponse]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type accountService interface {
	Create(context.Context, []account.Account) ([]account.Account, error)
	List(context.Context, []*big.Int) ([]account.Account, error)
}
