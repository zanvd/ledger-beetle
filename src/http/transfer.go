package http

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"

	"ledger-beetle/logging"
	"ledger-beetle/transfer"
)

type Transfer struct {
	ID              string        `json:"id"`
	DebitAccountID  string        `json:"debit_account_id"`
	CreditAccountID string        `json:"credit_account_id"`
	Amount          string        `json:"amount"`
	PendingID       string        `json:"pending_id"`
	UserData128     string        `json:"user_data_128"`
	UserData64      uint64        `json:"user_data_64"`
	UserData32      uint32        `json:"user_data_32"`
	Timeout         uint32        `json:"timeout"`
	Ledger          uint32        `json:"ledger"`
	Code            uint16        `json:"code"`
	Flags           TransferFlags `json:"flags"`
	Timestamp       uint64        `json:"timestamp"`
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
		Timestamp:       t.Timestamp,
	}
}

// TransferFlags mirrors TigerBeetle's transfer flags bitmask
// (see https://docs.tigerbeetle.com/reference/transfer/#flags), except for
// "imported", which requires caller-supplied timestamps and batch-ordering
// guarantees this API doesn't yet support.
type TransferFlags struct {
	Linked              bool `json:"linked"`
	Pending             bool `json:"pending"`
	PostPendingTransfer bool `json:"post_pending_transfer"`
	VoidPendingTransfer bool `json:"void_pending_transfer"`
	BalancingDebit      bool `json:"balancing_debit"`
	BalancingCredit     bool `json:"balancing_credit"`
	ClosingDebit        bool `json:"closing_debit"`
	ClosingCredit       bool `json:"closing_credit"`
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

type CreateTransferRequest struct {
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
	// random ID such as a UUIDv4 — the ledger stores transfers in an LSM tree
	// and random IDs measurably cost throughput.
	ID              *string       `json:"id,omitempty"`
	DebitAccountID  *string       `json:"debit_account_id,omitempty"`
	CreditAccountID *string       `json:"credit_account_id,omitempty"`
	Amount          *string       `json:"amount,omitempty"`
	PendingID       *string       `json:"pending_id,omitempty"`
	UserData128     *string       `json:"user_data_128,omitempty"`
	UserData64      *uint64       `json:"user_data_64,omitempty"`
	UserData32      *uint32       `json:"user_data_32,omitempty"`
	Timeout         *uint32       `json:"timeout,omitempty"`
	Ledger          *uint32       `json:"ledger,omitempty"`
	Code            *uint16       `json:"code,omitempty"`
	Flags           TransferFlags `json:"flags,omitempty"`
}

func (r CreateTransferRequest) parse() (*transfer.Transfer, []validationErr) {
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
	}, vErrs
}

// CreateTransferResponse reports the outcome of every transfer in the request.
// Every request index appears in exactly one of Created or Failed.
//
// Created also holds the transfers that already existed with exactly the
// fields submitted, which is how a recognised retry looks; Existing names
// those. See CreateExisting.
type CreateTransferResponse struct {
	Created  []Transfer       `json:"created"`
	Existing []CreateExisting `json:"existing"`
	Failed   []CreateFailure  `json:"failed"`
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
		logger.ErrorContext(r.Context(), "error creating transfers", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error creating transfers")
	}

	resp := CreateTransferResponse{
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

	return &response[CreateTransferResponse]{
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
	if len(ids) == 0 {
		logger.WarnContext(r.Context(), "no ID provided")
		return nil, newHandlerError(http.StatusBadRequest, "missing_id", "no ID provided")
	}
	if len(ids) > transfer.MaxDataSize {
		logger.WarnContext(r.Context(), "too many IDs", "count", len(ids))
		return nil, newHandlerError(http.StatusBadRequest, "too_many_ids", fmt.Sprintf("at most %d IDs may be requested at once", transfer.MaxDataSize))
	}

	transfers, err := h.transferService.List(r.Context(), ids)
	if err != nil {
		logger.ErrorContext(r.Context(), "error listing transfers", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error listing transfers")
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

const defaultTransferListLimit = 100

type ListByAccountRequest byAccountRequest

func newListByAccountRequest(r *http.Request) ListByAccountRequest {
	return ListByAccountRequest(newByAccountRequest(r))
}

func (r ListByAccountRequest) parse() (*transfer.AccountFilter, []validationErr) {
	f, vErrs := byAccountRequest(r).parse(transfer.MaxDataSize, defaultTransferListLimit)
	if vErrs != nil {
		return nil, vErrs
	}

	return &transfer.AccountFilter{
		AccountID:    f.AccountID,
		UserData128:  f.UserData128,
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        f.Limit,
		Debits:       f.Debits,
		Credits:      f.Credits,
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
		logger.ErrorContext(r.Context(), "error listing account transfers", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error listing account transfers")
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
	f, vErrs := queryRequest(r).parse(transfer.MaxDataSize, defaultTransferListLimit)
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
		logger.ErrorContext(r.Context(), "error querying transfers", "error", err)
		return nil, newHandlerError(http.StatusInternalServerError, "server_error", "error querying transfers")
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
