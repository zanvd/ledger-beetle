package http

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"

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
	Timestamp      uint64       `json:"timestamp"`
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
		Timestamp:      a.Timestamp,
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

// AccountBalance is a single historical balance snapshot of an account. It
// reflects the account's state immediately *after* the transfer identified
// by Timestamp executed, not before, so a chronological run of these shows
// how the balances moved transfer by transfer.
//
// Only accounts created with the "history" flag (see AccountFlags.History)
// retain these snapshots. An account created without it has none, and the
// endpoint returns an empty list rather than an error.
type AccountBalance struct {
	DebitsPending  string `json:"debits_pending"`
	DebitsPosted   string `json:"debits_posted"`
	CreditsPending string `json:"credits_pending"`
	CreditsPosted  string `json:"credits_posted"`
	Timestamp      uint64 `json:"timestamp"`
}

func newAccountBalanceFromService(b account.Balance) AccountBalance {
	return AccountBalance{
		DebitsPending:  b.DebitsPending.String(),
		DebitsPosted:   b.DebitsPosted.String(),
		CreditsPending: b.CreditsPending.String(),
		CreditsPosted:  b.CreditsPosted.String(),
		Timestamp:      b.Timestamp,
	}
}

const defaultAccountListLimit = 100

func parseBalanceFilter(id string, q url.Values) (account.BalanceFilter, []validationErr) {
	var vErrs []validationErr
	collect := func(vErr *validationErr) {
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}

	accountID, vErr := parseStrToBigInt(strings.TrimSpace(id), "id", "ID")
	collect(vErr)
	if vErr == nil && accountID.Sign() == 0 {
		collect(&validationErr{
			Field: "id",
			Key:   "zero_id",
			Msg:   "ID should not be zero.",
		})
	}

	// Left nil when absent: that reads as "filter disabled" downstream,
	// whereas parseStrToBigInt would report an empty string as malformed.
	var userData128 *big.Int
	if raw := q.Get("user_data_128"); raw != "" {
		userData128, vErr = parseStrToBigInt(raw, "user_data_128", "User data 128")
		collect(vErr)
	}

	userData64, vErr := parseUintQuery(q.Get("user_data_64"), 64, "user_data_64", "User data 64")
	collect(vErr)
	userData32, vErr := parseUintQuery(q.Get("user_data_32"), 32, "user_data_32", "User data 32")
	collect(vErr)
	code, vErr := parseUintQuery(q.Get("code"), 16, "code", "Code")
	collect(vErr)
	timestampMin, vErr := parseUintQuery(q.Get("timestamp_min"), 64, "timestamp_min", "Timestamp min")
	collect(vErr)
	timestampMax, vErr := parseUintQuery(q.Get("timestamp_max"), 64, "timestamp_max", "Timestamp max")
	collect(vErr)
	limit, vErr := parseUintQuery(q.Get("limit"), 32, "limit", "Limit")
	collect(vErr)
	if vErr == nil && limit > account.MaxFilterLimit {
		collect(&validationErr{
			Field: "limit",
			Key:   "out_of_bounds_limit",
			Msg:   fmt.Sprintf("Limit should be at most %d.", account.MaxFilterLimit),
		})
	}
	if limit == 0 {
		limit = defaultAccountListLimit
	}

	debits, vErr := parseBoolQuery(q.Get("debits"), "debits", "Debits")
	collect(vErr)
	credits, vErr := parseBoolQuery(q.Get("credits"), "credits", "Credits")
	collect(vErr)
	reversed, vErr := parseBoolQuery(q.Get("reversed"), "reversed", "Reversed")
	collect(vErr)

	// With neither side selected TigerBeetle matches nothing, so a caller
	// that named neither is taken to mean "both" rather than handed an
	// unexplained empty list. An empty value counts as not naming it at all.
	named := func(key string) bool { return q.Get(key) != "" }
	if !named("debits") && !named("credits") {
		debits, credits = true, true
	}

	if vErrs != nil {
		return account.BalanceFilter{}, vErrs
	}

	return account.BalanceFilter{
		AccountID:    accountID,
		UserData128:  userData128,
		TimestampMin: timestampMin,
		TimestampMax: timestampMax,
		UserData64:   userData64,
		Limit:        uint32(limit),
		UserData32:   uint32(userData32),
		Code:         uint16(code),
		Debits:       debits,
		Credits:      credits,
		Reversed:     reversed,
	}, nil
}

func (h *accountHandler) ListBalances(r *http.Request) (*response[[]AccountBalance], error) {
	logger := logging.LoggerFromContext(r.Context())

	filter, vErrs := parseBalanceFilter(r.PathValue("id"), r.URL.Query())
	if vErrs != nil {
		logger.WarnContext(r.Context(), "error parsing account balance filter", "error", vErrs)
		return nil, newHandlerValidationError("validation_error", "failed to validate request", vErrs)
	}

	balances, err := h.accountService.ListBalances(r.Context(), filter)
	if err != nil {
		logger.ErrorContext(r.Context(), "error listing account balances", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error listing account balances")
	}

	resp := make([]AccountBalance, 0, len(balances))
	for i := range balances {
		resp = append(resp, newAccountBalanceFromService(balances[i]))
	}

	return &response[[]AccountBalance]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type QueryAccountsRequest struct {
	UserData128  string
	UserData64   string
	UserData32   string
	Ledger       string
	Code         string
	TimestampMin string
	TimestampMax string
	Limit        string
	Reversed     string
}

func newQueryAccountsRequest(r *http.Request) QueryAccountsRequest {
	q := r.URL.Query()
	return QueryAccountsRequest{
		UserData128:  q.Get("user_data_128"),
		UserData64:   q.Get("user_data_64"),
		UserData32:   q.Get("user_data_32"),
		Ledger:       q.Get("ledger"),
		Code:         q.Get("code"),
		TimestampMin: q.Get("timestamp_min"),
		TimestampMax: q.Get("timestamp_max"),
		Limit:        q.Get("limit"),
		Reversed:     q.Get("reversed"),
	}
}

func (r QueryAccountsRequest) parse() (*account.QueryFilter, []validationErr) {
	var vErrs []validationErr
	collect := func(vErr *validationErr) {
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}

	var userData128 *big.Int
	var vErr *validationErr
	if r.UserData128 != "" {
		userData128, vErr = parseStrToBigInt(r.UserData128, "user_data_128", "User data 128")
		collect(vErr)
	}

	userData64, vErr := parseUintQuery(r.UserData64, 64, "user_data_64", "User data 64")
	collect(vErr)
	userData32, vErr := parseUintQuery(r.UserData32, 32, "user_data_32", "User data 32")
	collect(vErr)
	ledger, vErr := parseUintQuery(r.Ledger, 32, "ledger", "Ledger")
	collect(vErr)
	code, vErr := parseUintQuery(r.Code, 16, "code", "Code")
	collect(vErr)
	// A timestamp_min above timestamp_max is left as-is: TigerBeetle answers
	// an unsatisfiable filter with an empty result, not an error.
	timestampMin, vErr := parseUintQuery(r.TimestampMin, 64, "timestamp_min", "Timestamp min")
	collect(vErr)
	timestampMax, vErr := parseUintQuery(r.TimestampMax, 64, "timestamp_max", "Timestamp max")
	collect(vErr)
	limit, vErr := parseUintQuery(r.Limit, 32, "limit", "Limit")
	collect(vErr)
	if vErr == nil && limit > account.MaxFilterLimit {
		collect(&validationErr{
			Field: "limit",
			Key:   "out_of_bounds_limit",
			Msg:   fmt.Sprintf("Limit should be at most %d.", account.MaxFilterLimit),
		})
	}
	if limit == 0 {
		limit = defaultAccountListLimit
	}

	reversed, vErr := parseBoolQuery(r.Reversed, "reversed", "Reversed")
	collect(vErr)

	if vErrs != nil {
		return nil, vErrs
	}

	return &account.QueryFilter{
		UserData128:  userData128,
		TimestampMin: timestampMin,
		TimestampMax: timestampMax,
		UserData64:   userData64,
		Ledger:       uint32(ledger),
		Limit:        uint32(limit),
		UserData32:   uint32(userData32),
		Code:         uint16(code),
		Reversed:     reversed,
	}, nil
}

func (h *accountHandler) Query(r *http.Request) (*response[[]Account], error) {
	logger := logging.LoggerFromContext(r.Context())

	filter, vErrs := newQueryAccountsRequest(r).parse()
	if vErrs != nil {
		logger.WarnContext(r.Context(), "error parsing account query filter", "error", vErrs)
		return nil, newHandlerValidationError("validation_error", "failed to validate request", vErrs)
	}

	accounts, err := h.accountService.Query(r.Context(), *filter)
	if err != nil {
		logger.ErrorContext(r.Context(), "error querying accounts", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error querying accounts")
	}

	resp := make([]Account, 0, len(accounts))
	for i := range accounts {
		resp = append(resp, newAccountFromService(accounts[i]))
	}

	return &response[[]Account]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type accountService interface {
	Create(context.Context, []account.Account) (account.CreateResult, error)
	List(context.Context, []*big.Int) ([]account.Account, error)
	ListBalances(context.Context, account.BalanceFilter) ([]account.Balance, error)
	Query(context.Context, account.QueryFilter) ([]account.Account, error)
}
