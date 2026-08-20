package transfer

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	beetle "github.com/tigerbeetle/tigerbeetle-go"

	"ledger-beetle/logging"
)

var ledgerError = errors.New("ledger error")

type transfer struct {
	ID              *big.Int
	DebitAccountID  *big.Int
	CreditAccountID *big.Int
	Amount          *big.Int
	PendingID       *big.Int
	UserData128     *big.Int
	UserData64      uint64
	UserData32      uint32
	Timeout         uint32
	Ledger          uint32
	Code            uint16
	Flags           uint16
	Timestamp       uint64
}

func newTransferFromLedger(t beetle.Transfer) transfer {
	return transfer{
		ID:              t.ID.BigInt(),
		DebitAccountID:  t.DebitAccountID.BigInt(),
		CreditAccountID: t.CreditAccountID.BigInt(),
		Amount:          t.Amount.BigInt(),
		PendingID:       t.PendingID.BigInt(),
		UserData128:     t.UserData128.BigInt(),
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

func (t *transfer) initDefaults() {
	t.ID = beetle.ID().BigInt()
	if t.PendingID == nil {
		t.PendingID = new(big.Int)
	}
	if t.UserData128 == nil {
		t.UserData128 = new(big.Int)
	}
	if t.Amount == nil {
		// A zero amount is meaningful, not just a default: for
		// post_pending_transfer/void_pending_transfer it means "use the
		// full amount of the referenced pending transfer".
		t.Amount = new(big.Int)
	}
	if t.DebitAccountID == nil {
		// A zero debit account is meaningful, not just a default: for
		// post_pending_transfer/void_pending_transfer it means "use the
		// debit account of the referenced pending transfer".
		t.DebitAccountID = new(big.Int)
	}
	if t.CreditAccountID == nil {
		// Same as above, but for the credit account.
		t.CreditAccountID = new(big.Int)
	}
}

func (t *transfer) toLedger() beetle.Transfer {
	return beetle.Transfer{
		ID:              beetle.BigIntToUint128(t.ID),
		DebitAccountID:  beetle.BigIntToUint128(t.DebitAccountID),
		CreditAccountID: beetle.BigIntToUint128(t.CreditAccountID),
		Amount:          beetle.BigIntToUint128(t.Amount),
		PendingID:       beetle.BigIntToUint128(t.PendingID),
		UserData128:     beetle.BigIntToUint128(t.UserData128),
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

// MaxFilterLimit is TigerBeetle's per-batch result cap. Asking for more is a
// hard error (ErrTooMuchData) rather than a truncated response, so a request
// has to be capped before it goes out. Exported so the layer accepting a
// client-supplied limit caps it against the same number this package enforces.
const MaxFilterLimit = 8189

// accountFilter selects the transfers touching a single account. Every field
// except AccountID and Limit is an optional equality/range filter that
// TigerBeetle skips when it is zero.
type accountFilter struct {
	AccountID    *big.Int
	UserData128  *big.Int
	UserData64   uint64
	UserData32   uint32
	Code         uint16
	TimestampMin uint64
	TimestampMax uint64
	Limit        uint32
	Debits       bool
	Credits      bool
	Reversed     bool
}

func (f accountFilter) toLedger() beetle.AccountFilter {
	limit := f.Limit
	if limit > MaxFilterLimit {
		limit = MaxFilterLimit
	}

	accountID := f.AccountID
	if accountID == nil {
		accountID = new(big.Int)
	}
	userData128 := f.UserData128
	if userData128 == nil {
		userData128 = new(big.Int)
	}

	return beetle.AccountFilter{
		AccountID:    beetle.BigIntToUint128(accountID),
		UserData128:  beetle.BigIntToUint128(userData128),
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        limit,
		Flags: beetle.AccountFilterFlags{
			Debits:   f.Debits,
			Credits:  f.Credits,
			Reversed: f.Reversed,
		}.ToUint32(),
	}
}

// queryFilter selects transfers by their own fields, with no account
// involved. Every field except Limit is an optional equality/range filter
// that TigerBeetle skips when it is zero, so a filter that sets none of them
// matches every transfer.
type queryFilter struct {
	UserData128  *big.Int
	UserData64   uint64
	UserData32   uint32
	Ledger       uint32
	Code         uint16
	TimestampMin uint64
	TimestampMax uint64
	Limit        uint32
	Reversed     bool
}

func (f queryFilter) toLedger() beetle.QueryFilter {
	limit := f.Limit
	if limit > MaxFilterLimit {
		limit = MaxFilterLimit
	}

	userData128 := f.UserData128
	if userData128 == nil {
		userData128 = new(big.Int)
	}

	return beetle.QueryFilter{
		UserData128:  beetle.BigIntToUint128(userData128),
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Ledger:       f.Ledger,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        limit,
		Flags:        beetle.QueryFilterFlags{Reversed: f.Reversed}.ToUint32(),
	}
}

type Repository struct {
	ledger ledger
}

func NewRepository(l ledger) *Repository {
	return &Repository{ledger: l}
}

type repoCreateFailure struct {
	index int
	key   string
	msg   string
}

var createTransferErrors = map[beetle.CreateTransferStatus]struct {
	key string
	msg string
}{
	beetle.TransferLinkedEventFailed:                               {"transfer_linked_event_failed", "a linked event in the same batch failed"},
	beetle.TransferLinkedEventChainOpen:                            {"transfer_linked_event_chain_open", "the transfer is part of an incomplete linked event chain"},
	beetle.TransferImportedEventExpected:                           {"transfer_imported_event_expected", "an imported event was expected but not provided"},
	beetle.TransferImportedEventNotExpected:                        {"transfer_imported_event_not_expected", "an imported event was provided but not expected"},
	beetle.TransferTimestampMustBeZero:                             {"transfer_timestamp_must_be_zero", "the transfer timestamp must be zero"},
	beetle.TransferImportedEventTimestampOutOfRange:                {"transfer_imported_event_timestamp_out_of_range", "the imported event timestamp is out of range"},
	beetle.TransferImportedEventTimestampMustNotAdvance:            {"transfer_imported_event_timestamp_must_not_advance", "the imported event timestamp must not advance"},
	beetle.TransferReservedFlag:                                    {"transfer_reserved_flag", "the transfer has a reserved flag set"},
	beetle.TransferIDMustNotBeZero:                                 {"transfer_id_must_not_be_zero", "the transfer id must not be zero"},
	beetle.TransferIDMustNotBeIntMax:                               {"transfer_id_must_not_be_int_max", "the transfer id must not be the maximum integer value"},
	beetle.TransferExistsWithDifferentFlags:                        {"transfer_exists", "a transfer already exists with the same id but different flags"},
	beetle.TransferExistsWithDifferentPendingID:                    {"transfer_exists", "a transfer already exists with the same id but a different pending_id"},
	beetle.TransferExistsWithDifferentTimeout:                      {"transfer_exists", "a transfer already exists with the same id but a different timeout"},
	beetle.TransferExistsWithDifferentDebitAccountID:               {"transfer_exists", "a transfer already exists with the same id but a different debit_account_id"},
	beetle.TransferExistsWithDifferentCreditAccountID:              {"transfer_exists", "a transfer already exists with the same id but a different credit_account_id"},
	beetle.TransferExistsWithDifferentAmount:                       {"transfer_exists", "a transfer already exists with the same id but a different amount"},
	beetle.TransferExistsWithDifferentUserData128:                  {"transfer_exists", "a transfer already exists with the same id but different user_data_128"},
	beetle.TransferExistsWithDifferentUserData64:                   {"transfer_exists", "a transfer already exists with the same id but different user_data_64"},
	beetle.TransferExistsWithDifferentUserData32:                   {"transfer_exists", "a transfer already exists with the same id but different user_data_32"},
	beetle.TransferExistsWithDifferentLedger:                       {"transfer_exists", "a transfer already exists with the same id but a different ledger"},
	beetle.TransferExistsWithDifferentCode:                         {"transfer_exists", "a transfer already exists with the same id but a different code"},
	beetle.TransferExists:                                          {"transfer_exists", "a transfer already exists with this id"},
	beetle.TransferIDAlreadyFailed:                                 {"transfer_id_already_failed", "a transfer with this id already failed to be created"},
	beetle.TransferFlagsAreMutuallyExclusive:                       {"transfer_flags_are_mutually_exclusive", "the provided transfer flags are mutually exclusive"},
	beetle.TransferDebitAccountIDMustNotBeZero:                     {"transfer_debit_account_id_must_not_be_zero", "the debit account id must not be zero"},
	beetle.TransferDebitAccountIDMustNotBeIntMax:                   {"transfer_debit_account_id_must_not_be_int_max", "the debit account id must not be the maximum integer value"},
	beetle.TransferCreditAccountIDMustNotBeZero:                    {"transfer_credit_account_id_must_not_be_zero", "the credit account id must not be zero"},
	beetle.TransferCreditAccountIDMustNotBeIntMax:                  {"transfer_credit_account_id_must_not_be_int_max", "the credit account id must not be the maximum integer value"},
	beetle.TransferAccountsMustBeDifferent:                         {"transfer_accounts_must_be_different", "the debit and credit accounts must be different"},
	beetle.TransferPendingIDMustBeZero:                             {"transfer_pending_id_must_be_zero", "pending_id must be zero for this transfer"},
	beetle.TransferPendingIDMustNotBeZero:                          {"transfer_pending_id_must_not_be_zero", "pending_id must not be zero for this transfer"},
	beetle.TransferPendingIDMustNotBeIntMax:                        {"transfer_pending_id_must_not_be_int_max", "pending_id must not be the maximum integer value"},
	beetle.TransferPendingIDMustBeDifferent:                        {"transfer_pending_id_must_be_different", "pending_id must be different from the transfer id"},
	beetle.TransferTimeoutReservedForPendingTransfer:               {"transfer_timeout_reserved_for_pending_transfer", "timeout is reserved for pending transfers"},
	beetle.TransferClosingTransferMustBePending:                    {"transfer_closing_transfer_must_be_pending", "a closing transfer must be pending"},
	beetle.TransferLedgerMustNotBeZero:                             {"transfer_ledger_must_not_be_zero", "the transfer ledger must not be zero"},
	beetle.TransferCodeMustNotBeZero:                               {"transfer_code_must_not_be_zero", "the transfer code must not be zero"},
	beetle.TransferDebitAccountNotFound:                            {"transfer_debit_account_not_found", "the debit account was not found"},
	beetle.TransferCreditAccountNotFound:                           {"transfer_credit_account_not_found", "the credit account was not found"},
	beetle.TransferAccountsMustHaveTheSameLedger:                   {"transfer_accounts_must_have_the_same_ledger", "the debit and credit accounts must have the same ledger"},
	beetle.TransferTransferMustHaveTheSameLedgerAsAccounts:         {"transfer_must_have_the_same_ledger_as_accounts", "the transfer must have the same ledger as its accounts"},
	beetle.TransferPendingTransferNotFound:                         {"transfer_pending_transfer_not_found", "the pending transfer was not found"},
	beetle.TransferPendingTransferNotPending:                       {"transfer_pending_transfer_not_pending", "the referenced transfer is not pending"},
	beetle.TransferPendingTransferHasDifferentDebitAccountID:       {"transfer_pending_transfer_has_different_debit_account_id", "the pending transfer has a different debit_account_id"},
	beetle.TransferPendingTransferHasDifferentCreditAccountID:      {"transfer_pending_transfer_has_different_credit_account_id", "the pending transfer has a different credit_account_id"},
	beetle.TransferPendingTransferHasDifferentLedger:               {"transfer_pending_transfer_has_different_ledger", "the pending transfer has a different ledger"},
	beetle.TransferPendingTransferHasDifferentCode:                 {"transfer_pending_transfer_has_different_code", "the pending transfer has a different code"},
	beetle.TransferExceedsPendingTransferAmount:                    {"transfer_exceeds_pending_transfer_amount", "the transfer amount exceeds the pending transfer amount"},
	beetle.TransferPendingTransferHasDifferentAmount:               {"transfer_pending_transfer_has_different_amount", "the voiding transfer's amount must be zero or exactly match the pending transfer's amount"},
	beetle.TransferPendingTransferAlreadyPosted:                    {"transfer_pending_transfer_already_posted", "the pending transfer was already posted"},
	beetle.TransferPendingTransferAlreadyVoided:                    {"transfer_pending_transfer_already_voided", "the pending transfer was already voided"},
	beetle.TransferPendingTransferExpired:                          {"transfer_pending_transfer_expired", "the pending transfer has expired"},
	beetle.TransferImportedEventTimestampMustNotRegress:            {"transfer_imported_event_timestamp_must_not_regress", "the imported event timestamp must not regress"},
	beetle.TransferImportedEventTimestampMustPostdateDebitAccount:  {"transfer_imported_event_timestamp_must_postdate_debit_account", "the imported event timestamp must postdate the debit account"},
	beetle.TransferImportedEventTimestampMustPostdateCreditAccount: {"transfer_imported_event_timestamp_must_postdate_credit_account", "the imported event timestamp must postdate the credit account"},
	beetle.TransferImportedEventTimeoutMustBeZero:                  {"transfer_imported_event_timeout_must_be_zero", "timeout must be zero for imported events"},
	beetle.TransferDebitAccountAlreadyClosed:                       {"transfer_debit_account_already_closed", "the debit account is already closed"},
	beetle.TransferCreditAccountAlreadyClosed:                      {"transfer_credit_account_already_closed", "the credit account is already closed"},
	beetle.TransferOverflowsDebitsPending:                          {"transfer_overflows_debits_pending", "the transfer overflows the debit account's pending debits"},
	beetle.TransferOverflowsCreditsPending:                         {"transfer_overflows_credits_pending", "the transfer overflows the credit account's pending credits"},
	beetle.TransferOverflowsDebitsPosted:                           {"transfer_overflows_debits_posted", "the transfer overflows the debit account's posted debits"},
	beetle.TransferOverflowsCreditsPosted:                          {"transfer_overflows_credits_posted", "the transfer overflows the credit account's posted credits"},
	beetle.TransferOverflowsDebits:                                 {"transfer_overflows_debits", "the transfer overflows the debit account's debits"},
	beetle.TransferOverflowsCredits:                                {"transfer_overflows_credits", "the transfer overflows the credit account's credits"},
	beetle.TransferOverflowsTimeout:                                {"transfer_overflows_timeout", "the transfer overflows the maximum timeout"},
	beetle.TransferExceedsCredits:                                  {"transfer_exceeds_credits", "the transfer exceeds the debit account's credits"},
	beetle.TransferExceedsDebits:                                   {"transfer_exceeds_debits", "the transfer exceeds the credit account's debits"},
}

func mapCreateTransferError(ix int, s beetle.CreateTransferStatus) repoCreateFailure {
	if e, ok := createTransferErrors[s]; ok {
		return repoCreateFailure{index: ix, key: e.key, msg: e.msg}
	}
	return repoCreateFailure{
		index: ix,
		key:   "transfer_creation_failed",
		msg:   fmt.Sprintf("transfer creation failed with an unknown status: %s", s),
	}
}

type repoCreateResult struct {
	created []transfer
	failed  []repoCreateFailure
}

func (r Repository) create(ctx context.Context, transfers []transfer) (repoCreateResult, error) {
	logger := logging.LoggerFromContext(ctx)

	ledgerTransfers := make([]beetle.Transfer, len(transfers))
	for i := range transfers {
		transfers[i].initDefaults()
		ledgerTransfers[i] = transfers[i].toLedger()
	}

	ledgerRes, err := r.ledger.CreateTransfers(ledgerTransfers)
	if err != nil {
		return repoCreateResult{}, fmt.Errorf("error creating transfers: %v", err)
	}
	res := repoCreateResult{
		created: make([]transfer, 0),
		failed:  make([]repoCreateFailure, 0),
	}
	for i := range ledgerRes {
		if ledgerRes[i].Status == beetle.TransferCreated {
			t := transfers[i]
			t.Timestamp = ledgerRes[i].Timestamp
			res.created = append(res.created, t)
		} else {
			e := mapCreateTransferError(i, ledgerRes[i].Status)
			res.failed = append(res.failed, e)
			logger.WarnContext(
				ctx,
				"error creating transfer",
				"id", transfers[i].ID,
				"resultError", e,
				"originalStatus", ledgerRes[i].Status.String(),
			)
		}
	}

	return res, nil
}

func (r Repository) list(_ context.Context, ids []*big.Int) ([]transfer, error) {
	ledgerIDs := make([]beetle.Uint128, 0, len(ids))
	for i := range ids {
		ledgerIDs = append(ledgerIDs, beetle.BigIntToUint128(ids[i]))
	}

	transfers, err := r.ledger.LookupTransfers(ledgerIDs)
	if err != nil {
		return nil, fmt.Errorf("error listing transfers: %w: %v", ledgerError, err)
	}

	res := make([]transfer, 0, len(transfers))
	for i := range transfers {
		res = append(res, newTransferFromLedger(transfers[i]))
	}

	return res, nil
}

func (r Repository) listByAccount(_ context.Context, f accountFilter) ([]transfer, error) {
	transfers, err := r.ledger.GetAccountTransfers(f.toLedger())
	if err != nil {
		return nil, fmt.Errorf("error listing account transfers: %w: %v", ledgerError, err)
	}

	res := make([]transfer, 0, len(transfers))
	for i := range transfers {
		res = append(res, newTransferFromLedger(transfers[i]))
	}

	return res, nil
}

// query returns the transfers matching f. A filter nothing matches and one
// TigerBeetle considers unsatisfiable both come back as an empty result
// rather than an error.
//
// A query is not a point-in-time snapshot: transfers created concurrently
// may or may not be included, so two queries run back to back can disagree.
// That is TigerBeetle's documented behaviour, not something handled here.
func (r Repository) query(_ context.Context, f queryFilter) ([]transfer, error) {
	transfers, err := r.ledger.QueryTransfers(f.toLedger())
	if err != nil {
		return nil, fmt.Errorf("error querying transfers: %w: %v", ledgerError, err)
	}

	res := make([]transfer, 0, len(transfers))
	for i := range transfers {
		res = append(res, newTransferFromLedger(transfers[i]))
	}

	return res, nil
}

type ledger interface {
	CreateTransfers([]beetle.Transfer) ([]beetle.CreateTransferResult, error)
	LookupTransfers([]beetle.Uint128) ([]beetle.Transfer, error)
	GetAccountTransfers(beetle.AccountFilter) ([]beetle.Transfer, error)
	QueryTransfers(beetle.QueryFilter) ([]beetle.Transfer, error)
}
