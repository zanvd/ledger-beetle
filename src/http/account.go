package http

import (
	"context"
	"encoding/json"
	"fmt"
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

func (r CreateAccountReq) parse() (*account.Account, []validationErr) {
	var vErr *validationErr
	var vErrs []validationErr
	var ud128 *big.Int
	if r.UserData128 != nil {
		ud128, vErr = parseStrToBigInt(*r.UserData128, "user_data_128", "User data 128")
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}

	return &account.Account{
		UserData128: ud128,
		UserData64:  derefOr(r.UserData64, uint64(0)),
		UserData32:  derefOr(r.UserData32, uint32(0)),
		Ledger:      r.Ledger,
		Code:        r.Code,
	}, vErrs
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

func (h *accountHandler) Create(r *http.Request) (*response[[]CreateAccountResponse], error) {
	logger := logging.LoggerFromContext(r.Context())

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []CreateAccountReq
	if err := dec.Decode(&req); err != nil {
		logger.WarnContext(r.Context(), "error decoding body", "error", err)
		return nil, newHandlerError(http.StatusBadRequest, "invalid_request", "invalid request")
	}

	var validErrs [][]validationErr
	accounts := make([]account.Account, 0, len(req))
	for i := range req {
		if a, vErrs := req[i].parse(); vErrs != nil {
			logger.WarnContext(r.Context(), "error parsing account", "index", i, "error", vErrs)
			validErrs = append(validErrs, vErrs)
		} else {
			accounts = append(accounts, *a)
		}
	}
	if validErrs != nil {
		return nil, newHandlerValidationError("validation_error", "failed to validate request", validErrs...)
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

	return &response[[]CreateAccountResponse]{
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

func (h *accountHandler) List(r *http.Request) (*response[[]ListAccountResponse], error) {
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

	accounts, err := h.accountService.List(r.Context(), ids)
	if err != nil {
		logger.ErrorContext(r.Context(), "error listing accounts", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error listing accounts")
	}

	resp := make([]ListAccountResponse, len(accounts))
	for i := range accounts {
		resp[i] = toListAccountResponse(accounts[i])
	}

	return &response[[]ListAccountResponse]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type accountService interface {
	Create(context.Context, []account.Account) ([]account.Account, error)
	List(context.Context, []*big.Int) ([]account.Account, error)
}
