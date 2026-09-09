package httpsrv

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"strconv"

	"ledger-beetle/account"
	"ledger-beetle/logging"
)

// Account is one account as the ledger holds it. Every 128-bit field, and the
// timestamp, is carried as a decimal string rather than a JSON number: the
// values run past the 2^53 a JSON number is safely representable in, so a
// client parsing numbers as doubles would silently round them.
type Account struct {
	ID             string       `json:"id" description:"Account ID, a 128-bit unsigned integer as a decimal string." example:"1"`
	DebitsPending  string       `json:"debits_pending" description:"Sum of the pending transfers debiting this account, as a decimal string." example:"0"`
	DebitsPosted   string       `json:"debits_posted" description:"Sum of the posted transfers debiting this account, as a decimal string." example:"1000"`
	CreditsPending string       `json:"credits_pending" description:"Sum of the pending transfers crediting this account, as a decimal string." example:"0"`
	CreditsPosted  string       `json:"credits_posted" description:"Sum of the posted transfers crediting this account, as a decimal string." example:"1500"`
	UserData128    string       `json:"user_data_128" description:"Caller-defined 128-bit value, as a decimal string. Zero when unset." example:"0"`
	UserData64     uint64       `json:"user_data_64" description:"Caller-defined 64-bit value. Zero when unset." example:"0"`
	UserData32     uint32       `json:"user_data_32" description:"Caller-defined 32-bit value. Zero when unset." example:"0"`
	Reserved       uint32       `json:"reserved" description:"Reserved by TigerBeetle for future use. Always zero." example:"0"`
	Ledger         uint32       `json:"ledger" description:"Ledger this account belongs to. Transfers may only move value between accounts on the same ledger." example:"1"`
	Code           uint16       `json:"code" description:"Caller-defined account type." example:"100"`
	Flags          AccountFlags `json:"flags"`
	Timestamp      string       `json:"timestamp" description:"Commit time assigned by the cluster, in nanoseconds since the Unix epoch, as a decimal string." example:"1700000000000000000"`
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
		Timestamp:      strconv.FormatUint(a.Timestamp, 10),
	}
}

// AccountFlags mirrors TigerBeetle's account flags bitmask
// (see https://docs.tigerbeetle.com/reference/account/#flags).
type AccountFlags struct {
	Linked                     bool `json:"linked" description:"Chain this account to the next one in the request: either both succeed or both fail. Set it on every account of a chain but the last."`
	DebitsMustNotExceedCredits bool `json:"debits_must_not_exceed_credits" description:"Reject any transfer that would push this account's debits past its credits. Mutually exclusive with credits_must_not_exceed_debits."`
	CreditsMustNotExceedDebits bool `json:"credits_must_not_exceed_debits" description:"Reject any transfer that would push this account's credits past its debits. Mutually exclusive with debits_must_not_exceed_credits."`
	History                    bool `json:"history" description:"Retain a balance snapshot per transfer touching this account. Only accounts created with this flag have anything to return from GET /account/{id}/balance."`
	Imported                   bool `json:"imported" description:"Import the account with a caller-supplied timestamp instead of the cluster clock. Requires the timestamp field on create; rejected without it."`
	Closed                     bool `json:"closed" description:"The account is closed and rejects further transfers. Set by a closing transfer, not on create."`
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
		{4, &f.Imported},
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

type AccountCreateRequest struct {
	// ID is the account's idempotency key. Supplying one is what makes a
	// retry safe: if a create's response is lost, resubmitting the identical
	// request is recognised by its ID and reported as existing rather than
	// creating a second account. A caller that wants that guarantee should
	// generate the ID itself, before the first attempt, and reuse it for
	// every retry.
	//
	// Omitting it has the server generate one, which is convenient for a
	// caller that does not need retry-safety (a one-off backfill, say) but
	// gives it no way to retry: each attempt would mint a fresh ID and create
	// a duplicate.
	//
	// A caller generating its own should follow TigerBeetle's time-based
	// scheme (48-bit millisecond timestamp, 80 random bits) rather than a
	// random ID such as a UUIDv4 - the ledger stores accounts in an LSM tree
	// and random IDs measurably cost throughput.
	ID          *string      `json:"id,omitempty" description:"Idempotency key: a 128-bit unsigned integer as a decimal string. Supplying one is what makes a retry safe - resubmitting an identical request is recognised by its ID and reported under \"existing\" rather than creating a second account. Omit it and the server generates one, which is convenient for a caller that does not need retry-safety but leaves it no way to retry, since each attempt mints a fresh ID. Generate IDs using TigerBeetle's time-based scheme (48-bit millisecond timestamp, 80 random bits) rather than a random ID such as a UUIDv4: accounts are stored in an LSM tree and random IDs measurably cost throughput." example:"1"`
	UserData128 *string      `json:"user_data_128,omitempty" description:"Caller-defined 128-bit value, as a decimal string. Defaults to zero." example:"0"`
	UserData64  *uint64      `json:"user_data_64,omitempty" description:"Caller-defined 64-bit value. Defaults to zero." example:"0"`
	UserData32  *uint32      `json:"user_data_32,omitempty" description:"Caller-defined 32-bit value. Defaults to zero." example:"0"`
	Ledger      uint32       `json:"ledger" description:"Ledger this account belongs to. Must be non-zero." example:"1"`
	Code        uint16       `json:"code" description:"Caller-defined account type. Must be non-zero." example:"100"`
	Flags       AccountFlags `json:"flags"`
	// Timestamp is the account's own commit time, in nanoseconds since the
	// Unix epoch as a decimal string. It belongs exclusively to the imported
	// flag: it is required when AccountFlags.Imported is set, and rejected
	// when it is not, since a create without that flag takes its timestamp
	// from the cluster clock and TigerBeetle refuses a non-zero one outright.
	//
	// Only the format is validated here. The ledger itself enforces that the
	// timestamp is in the past and strictly greater than that of the last
	// account it committed, reporting
	// account_imported_event_timestamp_out_of_range,
	// _must_not_advance or _must_not_regress per account, so an import has to
	// submit accounts in ascending timestamp order. An imported transfer's
	// timestamp must in turn be at or after that of both accounts it touches,
	// so accounts have to be imported before the transfers referencing them.
	//
	// TigerBeetle recommends importing a batch as a single linked chain, so a
	// partial failure cannot leave part of the history committed and the whole
	// batch can be corrected and resubmitted under the same timestamps. That is
	// left to the caller rather than imposed here: setting AccountFlags.Linked
	// on every account but the last buys that atomicity, at the cost of
	// capping the request at one TigerBeetle batch, since a chain too long to
	// be submitted in one is failed rather than split (see chunk.Plan).
	Timestamp *string `json:"timestamp,omitempty" description:"The account's own commit time, in nanoseconds since the Unix epoch, as a decimal string. Belongs exclusively to the imported flag: required when flags.imported is set, rejected when it is not. The ledger enforces that the timestamp is in the past and strictly greater than that of the last account it committed, so an import has to submit accounts in ascending timestamp order; an imported transfer's timestamp must in turn be at or after that of both accounts it touches, so accounts have to be imported before the transfers referencing them." example:"1700000000000000000"`
}

func (r AccountCreateRequest) parse() (*account.Account, []validationErr) {
	var vErr *validationErr
	var vErrs []validationErr
	// Only the format is checked here. An ID of zero or of the maximum
	// 128-bit value is rejected by the ledger itself, per item, so one bad ID
	// fails only its own account instead of the whole batch the way a
	// validation error would.
	var id *big.Int
	if r.ID != nil {
		id, vErr = parseStrToBigInt(*r.ID, "id", "ID")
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
	var timestamp uint64
	timestamp, vErr = parseCreateTimestamp(r.Timestamp)
	if vErr != nil {
		vErrs = append(vErrs, *vErr)
	}

	return &account.Account{
		ID:          id,
		UserData128: ud128,
		UserData64:  derefOr(r.UserData64, uint64(0)),
		UserData32:  derefOr(r.UserData32, uint32(0)),
		Ledger:      r.Ledger,
		Code:        r.Code,
		Flags:       r.Flags.toUint16(),
		Timestamp:   timestamp,
	}, vErrs
}

// AccountCreateResult reports the outcome of every account in the request.
// Every request index appears in exactly one of Created or Failed.
//
// Created also holds the accounts that already existed with exactly the fields
// submitted, which is how a recognised retry looks; Existing names those. See
// CreateExisting.
type AccountCreateResult struct {
	Created  []Account        `json:"created" description:"The accounts that were created, plus those that already existed with exactly the fields submitted. Existing names the latter."`
	Existing []CreateExisting `json:"existing" description:"The request items the ledger reported as already existing - a recognised retry rather than a failure."`
	Failed   []CreateFailure  `json:"failed" description:"The request items the ledger rejected, each naming why."`
}

func (h *accountHandler) Create(r *http.Request) (*response[AccountCreateResult], error) {
	logger := logging.LoggerFromContext(r.Context())

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []AccountCreateRequest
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
		return nil, newServiceError(r.Context(), err, "error creating accounts")
	}

	resp := AccountCreateResult{
		Created:  make([]Account, 0, len(res.Created)),
		Existing: make([]CreateExisting, 0, len(res.Existing)),
		Failed:   make([]CreateFailure, 0, len(res.Failed)),
	}
	for i := range res.Created {
		resp.Created = append(resp.Created, newAccountFromService(res.Created[i]))
	}
	for i := range res.Existing {
		resp.Existing = append(resp.Existing, CreateExisting{
			Index:        res.Existing[i].Index,
			CreatedIndex: res.Existing[i].CreatedIndex,
		})
	}
	for i := range res.Failed {
		resp.Failed = append(resp.Failed, CreateFailure{
			Index:   res.Failed[i].Index,
			Key:     res.Failed[i].Key,
			Message: res.Failed[i].Msg,
		})
	}

	return &response[AccountCreateResult]{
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

	accounts, err := h.accountService.List(r.Context(), ids)
	if err != nil {
		return nil, newListIDsError(r.Context(), err, "error listing accounts")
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
	DebitsPending  string `json:"debits_pending" description:"The account's pending debits immediately after the transfer at this timestamp, as a decimal string." example:"0"`
	DebitsPosted   string `json:"debits_posted" description:"The account's posted debits immediately after the transfer at this timestamp, as a decimal string." example:"1000"`
	CreditsPending string `json:"credits_pending" description:"The account's pending credits immediately after the transfer at this timestamp, as a decimal string." example:"0"`
	CreditsPosted  string `json:"credits_posted" description:"The account's posted credits immediately after the transfer at this timestamp, as a decimal string." example:"1500"`
	Timestamp      string `json:"timestamp" description:"Commit time of the transfer that produced this snapshot, in nanoseconds since the Unix epoch, as a decimal string." example:"1700000000000000000"`
}

func newAccountBalanceFromService(b account.Balance) AccountBalance {
	return AccountBalance{
		DebitsPending:  b.DebitsPending.String(),
		DebitsPosted:   b.DebitsPosted.String(),
		CreditsPending: b.CreditsPending.String(),
		CreditsPosted:  b.CreditsPosted.String(),
		Timestamp:      strconv.FormatUint(b.Timestamp, 10),
	}
}

type ListBalancesRequest byAccountRequest

func newListBalancesRequest(r *http.Request) ListBalancesRequest {
	return ListBalancesRequest(newByAccountRequest(r))
}

func (r ListBalancesRequest) parse() (*account.BalanceFilter, []validationErr) {
	f, vErrs := byAccountRequest(r).parse()
	if vErrs != nil {
		return nil, vErrs
	}

	return &account.BalanceFilter{
		AccountID:    f.AccountID,
		UserData128:  f.UserData128,
		Debits:       f.Debits,
		Credits:      f.Credits,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		UserData64:   f.UserData64,
		Limit:        f.Limit,
		UserData32:   f.UserData32,
		Code:         f.Code,
		Reversed:     f.Reversed,
	}, nil
}

func (h *accountHandler) ListBalances(r *http.Request) (*response[[]AccountBalance], error) {
	logger := logging.LoggerFromContext(r.Context())

	filter, vErrs := newListBalancesRequest(r).parse()
	if vErrs != nil {
		logger.WarnContext(r.Context(), "error parsing account balance filter", "error", vErrs)
		return nil, newHandlerValidationError("validation_error", "failed to validate request", vErrs)
	}

	balances, err := h.accountService.ListBalances(r.Context(), *filter)
	if err != nil {
		return nil, newServiceError(r.Context(), err, "error listing account balances")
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

type QueryAccountsRequest queryRequest

func newQueryAccountsRequest(r *http.Request) QueryAccountsRequest {
	return QueryAccountsRequest(newQueryRequest(r))
}

func (r QueryAccountsRequest) parse() (*account.QueryFilter, []validationErr) {
	f, vErrs := queryRequest(r).parse()
	if vErrs != nil {
		return nil, vErrs
	}

	return &account.QueryFilter{
		UserData128:  f.UserData128,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		UserData64:   f.UserData64,
		Ledger:       f.Ledger,
		Limit:        f.Limit,
		UserData32:   f.UserData32,
		Code:         f.Code,
		Reversed:     f.Reversed,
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
		return nil, newServiceError(r.Context(), err, "error querying accounts")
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
