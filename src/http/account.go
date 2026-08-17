package http

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"

	"ledger-beetle/account"
	"ledger-beetle/logging"
)

type Account struct {
	ID             string       `json:"id"`
	DebitsPending  string       `json:"debits_pending"`
	DebitsPosted   string       `json:"debits_posted"`
	CreditsPending string       `json:"credits_pending"`
	CreditsPosted  string       `json:"credits_posted"`
	UserData128    string       `json:"user_data_128"`
	UserData64     uint64       `json:"user_data_64"`
	UserData32     uint32       `json:"user_data_32"`
	Reserved       uint32       `json:"reserved"`
	Ledger         uint32       `json:"ledger"`
	Code           uint16       `json:"code"`
	Flags          AccountFlags `json:"flags"`
}

func newAccountFromService(a account.Account) Account {
	return Account{
		ID:             a.ID.String(),
		DebitsPending:  a.DebitsPending.String(),
		DebitsPosted:   a.DebitsPosted.String(),
		CreditsPending: a.CreditsPending.String(),
		CreditsPosted:  a.CreditsPosted.String(),
		UserData128:    a.UserData128.String(),
		UserData64:     a.UserData64,
		UserData32:     a.UserData32,
		Reserved:       a.Reserved,
		Ledger:         a.Ledger,
		Code:           a.Code,
		Flags:          accountFlagsFromUint16(a.Flags),
	}
}

// AccountFlags mirrors TigerBeetle's account flags bitmask
// (see https://docs.tigerbeetle.com/reference/account/#flags), except for
// "imported", which requires caller-supplied timestamps and batch-ordering
// guarantees this API doesn't yet support.
type AccountFlags struct {
	Linked                     bool `json:"linked"`
	DebitsMustNotExceedCredits bool `json:"debits_must_not_exceed_credits"`
	CreditsMustNotExceedDebits bool `json:"credits_must_not_exceed_debits"`
	History                    bool `json:"history"`
	Closed                     bool `json:"closed"`
}

// bits returns each flag paired with its TigerBeetle bit position, declared
// once so toUint16 and accountFlagsFromUint16 share a single source of
// truth instead of hand-duplicating bit positions in both directions.
func (f *AccountFlags) bits() []flagBit {
	return []flagBit{
		{0, &f.Linked},
		{1, &f.DebitsMustNotExceedCredits},
		{2, &f.CreditsMustNotExceedDebits},
		{3, &f.History},
		// bit 4 reserved for "imported" (unsupported, see type comment above)
		{5, &f.Closed},
	}
}

func (f AccountFlags) toUint16() uint16 {
	return encodeFlags((&f).bits())
}

func accountFlagsFromUint16(flags uint16) AccountFlags {
	var f AccountFlags
	decodeFlags(flags, f.bits())
	return f
}

type accountHandler struct {
	accountService accountService
}

func newAccountHandler(as accountService) *accountHandler {
	return &accountHandler{
		accountService: as,
	}
}

type CreateAccountReq struct {
	UserData128 *string      `json:"user_data_128,omitempty"`
	UserData64  *uint64      `json:"user_data_64,omitempty"`
	UserData32  *uint32      `json:"user_data_32,omitempty"`
	Ledger      uint32       `json:"ledger"`
	Code        uint16       `json:"code"`
	Flags       AccountFlags `json:"flags,omitempty"`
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
		Flags:       r.Flags.toUint16(),
	}, vErrs
}

type CreateAccountResponse struct {
	Created []Account       `json:"created"`
	Failed  []CreateFailure `json:"failed"`
}

func (h *accountHandler) Create(r *http.Request) (*response[CreateAccountResponse], error) {
	logger := logging.LoggerFromContext(r.Context())

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []CreateAccountReq
	if err := dec.Decode(&req); err != nil {
		logger.WarnContext(r.Context(), "error decoding body", "error", err)
		return nil, newHandlerError(http.StatusBadRequest, "invalid_request", "invalid request")
	}

	var validErrs []validationErr
	accounts := make([]account.Account, 0, len(req))
	for i := range req {
		if a, vErrs := req[i].parse(); vErrs != nil {
			logger.WarnContext(r.Context(), "error parsing account", "index", i, "error", vErrs)
			for _, vErr := range vErrs {
				vErr.Index = i
				validErrs = append(validErrs, vErr)
			}
		} else {
			accounts = append(accounts, *a)
		}
	}
	if validErrs != nil {
		return nil, newHandlerValidationError("validation_error", "failed to validate request", validErrs)
	}

	res, err := h.accountService.Create(r.Context(), accounts)
	if err != nil {
		logger.ErrorContext(r.Context(), "error creating accounts", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error creating accounts")
	}

	resp := CreateAccountResponse{
		Created: make([]Account, 0, len(res.Created)),
		Failed:  make([]CreateFailure, 0, len(res.Failed)),
	}
	for i := range res.Created {
		resp.Created = append(resp.Created, newAccountFromService(res.Created[i]))
	}
	for i := range res.Failed {
		resp.Failed = append(resp.Failed, CreateFailure{
			Index:   res.Failed[i].Index,
			Key:     res.Failed[i].Key,
			Message: res.Failed[i].Msg,
		})
	}

	return &response[CreateAccountResponse]{
		Code: http.StatusCreated,
		Data: resp,
	}, nil
}

func (h *accountHandler) List(r *http.Request) (*response[[]Account], error) {
	logger := logging.LoggerFromContext(r.Context())

	ids, vErr := parseIDListQuery(r.URL.Query().Get("id"))
	if vErr != nil {
		logger.WarnContext(r.Context(), "invalid id", "field", vErr.Field, "key", vErr.Key)
		return nil, newHandlerError(http.StatusBadRequest, vErr.Key, vErr.Msg)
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

	resp := make([]Account, len(accounts))
	for i := range accounts {
		resp[i] = newAccountFromService(accounts[i])
	}

	return &response[[]Account]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type accountService interface {
	Create(context.Context, []account.Account) (account.CreateResult, error)
	List(context.Context, []*big.Int) ([]account.Account, error)
}
