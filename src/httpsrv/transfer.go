package httpsrv

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"strconv"

	"ledger-beetle/logging"
	"ledger-beetle/transfer"
)

// Transfer is one transfer as the ledger holds it. Every 128-bit field, and
// the timestamp, is carried as a decimal string rather than a JSON number: the
// values run past the 2^53 a JSON number is safely representable in, so a
// client parsing numbers as doubles would silently round them.
type Transfer struct {
	ID              string        `json:"id" description:"Transfer ID, a 128-bit unsigned integer as a decimal string." example:"1"`
	DebitAccountID  string        `json:"debit_account_id" description:"ID of the account debited, as a decimal string." example:"1"`
	CreditAccountID string        `json:"credit_account_id" description:"ID of the account credited, as a decimal string." example:"2"`
	Amount          string        `json:"amount" description:"Amount moved, a 128-bit unsigned integer as a decimal string." example:"1000"`
	PendingID       string        `json:"pending_id" description:"ID of the pending transfer this one posts or voids, as a decimal string. Zero unless flags.post_pending_transfer or flags.void_pending_transfer is set." example:"0"`
	UserData128     string        `json:"user_data_128" description:"Caller-defined 128-bit value, as a decimal string. Zero when unset." example:"0"`
	UserData64      uint64        `json:"user_data_64" description:"Caller-defined 64-bit value. Zero when unset." example:"0"`
	UserData32      uint32        `json:"user_data_32" description:"Caller-defined 32-bit value. Zero when unset." example:"0"`
	Timeout         uint32        `json:"timeout" description:"Seconds a pending transfer stays pending before the ledger voids it automatically. Zero unless flags.pending is set." example:"0"`
	Ledger          uint32        `json:"ledger" description:"Ledger the transfer moved value on. Both accounts must be on it." example:"1"`
	Code            uint16        `json:"code" description:"Caller-defined transfer type." example:"100"`
	Flags           TransferFlags `json:"flags"`
	Timestamp       string        `json:"timestamp" description:"Commit time assigned by the cluster, in nanoseconds since the Unix epoch, as a decimal string." example:"1700000000000000000"`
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
		Flags:           transferFlagsFromUint16(t.Flags),
		Timestamp:       strconv.FormatUint(t.Timestamp, 10),
	}
}

// TransferFlags mirrors TigerBeetle's transfer flags bitmask
// (see https://docs.tigerbeetle.com/reference/transfer/#flags).
type TransferFlags struct {
	Linked              bool `json:"linked" description:"Chain this transfer to the next one in the request: either both succeed or both fail. Set it on every transfer of a chain but the last."`
	Pending             bool `json:"pending" description:"Reserve the amount instead of moving it. A pending transfer is later posted or voided, or expires once its timeout elapses."`
	PostPendingTransfer bool `json:"post_pending_transfer" description:"Post the pending transfer named by pending_id, moving the reserved amount for real."`
	VoidPendingTransfer bool `json:"void_pending_transfer" description:"Void the pending transfer named by pending_id, releasing the reserved amount."`
	BalancingDebit      bool `json:"balancing_debit" description:"Transfer at most amount, reduced to whatever the debit account's balance allows."`
	BalancingCredit     bool `json:"balancing_credit" description:"Transfer at most amount, reduced to whatever the credit account's balance allows."`
	ClosingDebit        bool `json:"closing_debit" description:"Close the debit account once this transfer commits. Requires flags.pending."`
	ClosingCredit       bool `json:"closing_credit" description:"Close the credit account once this transfer commits. Requires flags.pending."`
	Imported            bool `json:"imported" description:"Import the transfer with a caller-supplied timestamp instead of the cluster clock. Requires the timestamp field on create; rejected without it, and cannot be combined with a timeout."`
}

// bits returns each flag paired with its TigerBeetle bit position, declared
// once so toUint16 and transferFlagsFromUint16 share a single source of
// truth instead of hand-duplicating bit positions in both directions.
func (f *TransferFlags) bits() []flagBit {
	return []flagBit{
		{0, &f.Linked},
		{1, &f.Pending},
		{2, &f.PostPendingTransfer},
		{3, &f.VoidPendingTransfer},
		{4, &f.BalancingDebit},
		{5, &f.BalancingCredit},
		{6, &f.ClosingDebit},
		{7, &f.ClosingCredit},
		{8, &f.Imported},
	}
}

func (f TransferFlags) toUint16() uint16 {
	return encodeFlags((&f).bits())
}

func transferFlagsFromUint16(flags uint16) TransferFlags {
	var f TransferFlags
	decodeFlags(flags, f.bits())
	return f
}

type transferHandler struct {
	transferService transferService
}

func newTransferHandler(ts transferService) *transferHandler {
	return &transferHandler{
		transferService: ts,
	}
}

type TransferCreateRequest struct {
	// ID is the transfer's idempotency key. Supplying one is what makes a
	// retry safe: if a create's response is lost, resubmitting the identical
	// request is recognised by its ID and reported as existing rather than
	// moving the money a second time. A caller that wants that guarantee
	// should generate the id itself, before the first attempt, and reuse it
	// for every retry.
	//
	// Omitting it has the server generate one, which is convenient for a
	// caller that does not need retry-safety (a one-off backfill, say) but
	// gives it no way to retry: each attempt would mint a fresh id and create
	// a duplicate transfer.
	//
	// A caller generating its own should follow TigerBeetle's time-based
	// scheme (48-bit millisecond timestamp, 80 random bits) rather than a
	// random ID such as a UUIDv4 - the ledger stores transfers in an LSM tree
	// and random IDs measurably cost throughput.
	ID              *string       `json:"id,omitempty" description:"Idempotency key: a 128-bit unsigned integer as a decimal string. Supplying one is what makes a retry safe - resubmitting an identical request is recognised by its ID and reported under \"existing\" rather than moving the money a second time. Omit it and the server generates one, which is convenient for a caller that does not need retry-safety but leaves it no way to retry, since each attempt mints a fresh ID. Generate IDs using TigerBeetle's time-based scheme (48-bit millisecond timestamp, 80 random bits) rather than a random ID such as a UUIDv4: transfers are stored in an LSM tree and random IDs measurably cost throughput." example:"1"`
	DebitAccountID  *string       `json:"debit_account_id,omitempty" description:"ID of the account to debit, as a decimal string. Required except when posting or voiding a pending transfer." example:"1"`
	CreditAccountID *string       `json:"credit_account_id,omitempty" description:"ID of the account to credit, as a decimal string. Required except when posting or voiding a pending transfer." example:"2"`
	Amount          *string       `json:"amount,omitempty" description:"Amount to move, a 128-bit unsigned integer as a decimal string." example:"1000"`
	PendingID       *string       `json:"pending_id,omitempty" description:"ID of the pending transfer to post or void, as a decimal string. Required with flags.post_pending_transfer or flags.void_pending_transfer, rejected otherwise."`
	UserData128     *string       `json:"user_data_128,omitempty" description:"Caller-defined 128-bit value, as a decimal string. Defaults to zero." example:"0"`
	UserData64      *uint64       `json:"user_data_64,omitempty" description:"Caller-defined 64-bit value. Defaults to zero." example:"0"`
	UserData32      *uint32       `json:"user_data_32,omitempty" description:"Caller-defined 32-bit value. Defaults to zero." example:"0"`
	Timeout         *uint32       `json:"timeout,omitempty" description:"Seconds a pending transfer stays pending before the ledger voids it automatically. Only valid with flags.pending, and never with flags.imported."`
	Ledger          *uint32       `json:"ledger,omitempty" description:"Ledger to move value on. Both accounts must be on it. Must be non-zero." example:"1"`
	Code            *uint16       `json:"code,omitempty" description:"Caller-defined transfer type. Must be non-zero." example:"100"`
	Flags           TransferFlags `json:"flags"`
	// Timestamp is the transfer's own commit time, in nanoseconds since the
	// Unix epoch as a decimal string. It belongs exclusively to the imported
	// flag: it is required when TransferFlags.Imported is set, and rejected
	// when it is not, since a create without that flag takes its timestamp
	// from the cluster clock and TigerBeetle refuses a non-zero one outright.
	//
	// Only the format is validated here. The ledger itself enforces that the
	// timestamp is in the past, strictly greater than that of the last
	// transfer it committed, and at or after that of both accounts the
	// transfer touches - so accounts have to be imported (or already exist)
	// before the transfers referencing them, and transfers have to be
	// submitted in ascending timestamp order. Those are reported per transfer
	// as transfer_imported_event_timestamp_out_of_range,
	// _must_not_advance, _must_not_regress and
	// _must_postdate_debit_account/_credit_account. An imported transfer also
	// cannot carry a timeout (transfer_imported_event_timeout_must_be_zero).
	//
	// TigerBeetle recommends importing a batch as a single linked chain, so a
	// partial failure cannot leave part of the history committed and the whole
	// batch can be corrected and resubmitted under the same timestamps. That is
	// left to the caller rather than imposed here: setting TransferFlags.Linked
	// on every transfer but the last buys that atomicity, at the cost of
	// capping the request at one TigerBeetle batch, since a chain too long to
	// be submitted in one is failed rather than split (see chunk.Plan).
	Timestamp *string `json:"timestamp,omitempty" description:"The transfer's own commit time, in nanoseconds since the Unix epoch, as a decimal string. Belongs exclusively to the imported flag: required when flags.imported is set, rejected when it is not. The ledger enforces that the timestamp is in the past, strictly greater than that of the last transfer it committed, and at or after that of both accounts the transfer touches - so accounts have to be imported (or already exist) before the transfers referencing them, and transfers have to be submitted in ascending timestamp order." example:"1700000000000000000"`
}

func (r TransferCreateRequest) parse() (*transfer.Transfer, []validationErr) {
	var vErr *validationErr
	var vErrs []validationErr
	var id *big.Int
	if r.ID != nil {
		id, vErr = parseStrToBigInt(*r.ID, "id", "ID")
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}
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
	var timestamp uint64
	timestamp, vErr = parseCreateTimestamp(r.Timestamp)
	if vErr != nil {
		vErrs = append(vErrs, *vErr)
	}
	return &transfer.Transfer{
		ID:              id,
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
		Flags:           r.Flags.toUint16(),
		Timestamp:       timestamp,
	}, vErrs
}

// TransferCreateResult reports the outcome of every transfer in the request.
// Every request index appears in exactly one of Created or Failed.
//
// Created also holds the transfers that already existed with exactly the
// fields submitted, which is how a recognised retry looks; Existing names
// those. See CreateExisting.
type TransferCreateResult struct {
	Created  []Transfer       `json:"created" description:"The transfers that were created, plus those that already existed with exactly the fields submitted. Existing names the latter."`
	Existing []CreateExisting `json:"existing" description:"The request items the ledger reported as already existing - a recognised retry rather than a failure."`
	Failed   []CreateFailure  `json:"failed" description:"The request items the ledger rejected, each naming why."`
}

func (h *transferHandler) Create(r *http.Request) (*response[TransferCreateResult], error) {
	logger := logging.LoggerFromContext(r.Context())

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []TransferCreateRequest
	if err := dec.Decode(&req); err != nil {
		logger.WarnContext(r.Context(), "error decoding body", "error", err)
		return nil, newHandlerError(http.StatusBadRequest, "invalid_request", "invalid request")
	}

	var validErrs []validationErr
	transfers := make([]transfer.Transfer, 0, len(req))
	for i := range req {
		if t, vErrs := req[i].parse(); vErrs != nil {
			logger.WarnContext(r.Context(), "error parsing transfer", "index", i, "error", vErrs)
			for _, vErr := range vErrs {
				vErr.Index = i
				validErrs = append(validErrs, vErr)
			}
		} else {
			transfers = append(transfers, *t)
		}
	}
	if validErrs != nil {
		return nil, newHandlerValidationError("validation_error", "failed to validate request", validErrs)
	}

	res, err := h.transferService.Create(r.Context(), transfers)
	if err != nil {
		return nil, newServiceError(r.Context(), err, "error creating transfers")
	}

	resp := TransferCreateResult{
		Created:  make([]Transfer, 0, len(res.Created)),
		Existing: make([]CreateExisting, 0, len(res.Existing)),
		Failed:   make([]CreateFailure, 0, len(res.Failed)),
	}
	for i := range res.Created {
		resp.Created = append(resp.Created, newTransferFromService(res.Created[i]))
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

	return &response[TransferCreateResult]{
		Code: http.StatusCreated,
		Data: resp,
	}, nil
}

func (h *transferHandler) List(r *http.Request) (*response[[]Transfer], error) {
	logger := logging.LoggerFromContext(r.Context())

	ids, vErr := parseIDListQuery(r.URL.Query().Get("id"))
	if vErr != nil {
		logger.WarnContext(r.Context(), "invalid id", "field", vErr.Field, "key", vErr.Key)
		return nil, newHandlerError(http.StatusBadRequest, vErr.Key, vErr.Msg)
	}

	transfers, err := h.transferService.List(r.Context(), ids)
	if err != nil {
		return nil, newListIDsError(r.Context(), err, "error listing transfers")
	}

	resp := make([]Transfer, 0, len(transfers))
	for _, t := range transfers {
		resp = append(resp, newTransferFromService(t))
	}

	return &response[[]Transfer]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type ListByAccountRequest byAccountRequest

func newListByAccountRequest(r *http.Request) ListByAccountRequest {
	return ListByAccountRequest(newByAccountRequest(r))
}

func (r ListByAccountRequest) parse() (*transfer.AccountFilter, []validationErr) {
	f, vErrs := byAccountRequest(r).parse()
	if vErrs != nil {
		return nil, vErrs
	}

	return &transfer.AccountFilter{
		AccountID:    f.AccountID,
		UserData128:  f.UserData128,
		Debits:       f.Debits,
		Credits:      f.Credits,
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        f.Limit,
		Reversed:     f.Reversed,
	}, nil
}

func (h *transferHandler) ListByAccount(r *http.Request) (*response[[]Transfer], error) {
	logger := logging.LoggerFromContext(r.Context())

	filter, vErrs := newListByAccountRequest(r).parse()
	if vErrs != nil {
		logger.WarnContext(r.Context(), "error parsing account transfers filter", "error", vErrs)
		return nil, newHandlerValidationError("validation_error", "failed to validate request", vErrs)
	}

	transfers, err := h.transferService.ListByAccount(r.Context(), *filter)
	if err != nil {
		return nil, newServiceError(r.Context(), err, "error listing account transfers")
	}

	resp := make([]Transfer, 0, len(transfers))
	for i := range transfers {
		resp = append(resp, newTransferFromService(transfers[i]))
	}

	return &response[[]Transfer]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type QueryTransfersRequest queryRequest

func newQueryTransfersRequest(r *http.Request) QueryTransfersRequest {
	return QueryTransfersRequest(newQueryRequest(r))
}

func (r QueryTransfersRequest) parse() (*transfer.QueryFilter, []validationErr) {
	f, vErrs := queryRequest(r).parse()
	if vErrs != nil {
		return nil, vErrs
	}

	return &transfer.QueryFilter{
		UserData128:  f.UserData128,
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Ledger:       f.Ledger,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        f.Limit,
		Reversed:     f.Reversed,
	}, nil
}

func (h *transferHandler) Query(r *http.Request) (*response[[]Transfer], error) {
	logger := logging.LoggerFromContext(r.Context())

	filter, vErrs := newQueryTransfersRequest(r).parse()
	if vErrs != nil {
		logger.WarnContext(r.Context(), "error parsing transfer query filter", "error", vErrs)
		return nil, newHandlerValidationError("validation_error", "failed to validate request", vErrs)
	}

	transfers, err := h.transferService.Query(r.Context(), *filter)
	if err != nil {
		return nil, newServiceError(r.Context(), err, "error querying transfers")
	}

	resp := make([]Transfer, 0, len(transfers))
	for i := range transfers {
		resp = append(resp, newTransferFromService(transfers[i]))
	}

	return &response[[]Transfer]{
		Code: http.StatusOK,
		Data: resp,
	}, nil
}

type transferService interface {
	Create(context.Context, []transfer.Transfer) (transfer.CreateResult, error)
	List(context.Context, []*big.Int) ([]transfer.Transfer, error)
	ListByAccount(context.Context, transfer.AccountFilter) ([]transfer.Transfer, error)
	Query(context.Context, transfer.QueryFilter) ([]transfer.Transfer, error)
}
