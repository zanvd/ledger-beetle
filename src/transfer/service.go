package transfer

import (
	"context"
	"fmt"
	"math/big"

	"ledger-beetle/event"
	"ledger-beetle/logging"
	"ledger-beetle/validation"
)

type Service struct {
	pubGroup *event.Group[Transfer]
	repo     repo
}

func NewService(p publisher, r repo) *Service {
	return &Service{
		pubGroup: event.NewGroup(p, CreateTransferDest, "transfer", func(t Transfer) *big.Int { return t.ID }),
		repo:     r,
	}
}

type Transfer struct {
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

func (t Transfer) imported() bool {
	return t.Flags&flagImported != 0
}

func newTransferFromRepo(t transfer) Transfer {
	return Transfer{
		ID:              t.ID,
		DebitAccountID:  t.DebitAccountID,
		CreditAccountID: t.CreditAccountID,
		Amount:          t.Amount,
		PendingID:       t.PendingID,
		UserData128:     t.UserData128,
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

func (t Transfer) toRepo() transfer {
	return transfer{
		ID:              t.ID,
		DebitAccountID:  t.DebitAccountID,
		CreditAccountID: t.CreditAccountID,
		Amount:          t.Amount,
		PendingID:       t.PendingID,
		UserData128:     t.UserData128,
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

// CreateResult reports the outcome of every transfer in a create request.
// Every index of the request appears in exactly one of Created or Failed.
//
// Created also holds the transfers that already existed with exactly the
// fields submitted, which is what a retry of a create whose response was lost
// looks like. Existing names those, so a caller that has to tell a fresh
// transfer apart from a recognised retry still can, while one that only cares
// that the transfer is now in the ledger can ignore it.
type CreateResult struct {
	Created  []Transfer
	Existing []CreateExisting
	Failed   []CreateFailure
}

// CreateExisting marks one transfer of a create request that the ledger
// reported as already existing with exactly the fields submitted. Index is its
// position in the request; CreatedIndex is its position in
// CreateResult.Created.
type CreateExisting struct {
	Index        int
	CreatedIndex int
}

type CreateFailure struct {
	Index int
	Key   string
	Msg   string
}

// CreateTransferDest is the event destination (Kafka topic / RabbitMQ
// queue) transfer creation events are published to. Exported so callers
// wiring up the event publisher (e.g. main.go) can declare it upfront.
//
// A transfer that already existed is published here again, because it is part
// of CreateResult.Created: a retried create re-emits the event its lost
// original already emitted. Consumers that must not process a transfer twice
// are expected to deduplicate by ID; this service does not attempt to.
var CreateTransferDest = "transfer.create"

func validateCreate(transfers []Transfer) []validation.FieldError {
	var vErrs []validation.FieldError
	collect := func(fErr *validation.FieldError, i int) {
		if fErr != nil {
			vErrs = append(vErrs, fErr.AtIndex(i))
		}
	}

	for i := range transfers {
		collect(validation.Uint128(transfers[i].ID, "id", "ID"), i)
		collect(validation.Uint128(transfers[i].DebitAccountID, "debit_account_id", "Debit account ID"), i)
		collect(validation.Uint128(transfers[i].CreditAccountID, "credit_account_id", "Credit account ID"), i)
		collect(validation.Uint128(transfers[i].Amount, "amount", "Amount"), i)
		collect(validation.Uint128(transfers[i].PendingID, "pending_id", "Pending ID"), i)
		collect(validation.Uint128(transfers[i].UserData128, "user_data_128", "User data 128"), i)

		imported := transfers[i].imported()
		switch {
		case imported && transfers[i].Timestamp == 0:
			vErrs = append(vErrs, validation.MissingTimestamp().AtIndex(i))
		case !imported && transfers[i].Timestamp != 0:
			vErrs = append(vErrs, validation.UnexpectedTimestamp().AtIndex(i))
		}
		// The first transfer sets the expectation the rest are held to.
		if i > 0 && imported != transfers[0].imported() {
			vErrs = append(vErrs, validation.MixedImportedBatch().AtIndex(i))
		}
	}
	return vErrs
}

func (s Service) Create(ctx context.Context, transfers []Transfer) (CreateResult, error) {
	logger := logging.LoggerFromContext(ctx)

	if vErrs := validateCreate(transfers); vErrs != nil {
		logger.WarnContext(ctx, "invalid create transfers request", "errors", vErrs)
		return CreateResult{}, validation.NewError(vErrs)
	}

	ts := make([]transfer, 0, len(transfers))
	for i := range transfers {
		ts = append(ts, transfers[i].toRepo())
	}

	repoRes, err := s.repo.create(ctx, ts)
	if err != nil {
		logger.ErrorContext(ctx, "error creating transfers", "error", err)
		return CreateResult{}, fmt.Errorf("error creating transfers: %w", err)
	}

	res := CreateResult{
		Created:  make([]Transfer, 0, len(repoRes.created)),
		Existing: make([]CreateExisting, 0, len(repoRes.existing)),
		Failed:   make([]CreateFailure, 0, len(repoRes.failed)),
	}
	for i := range repoRes.created {
		res.Created = append(res.Created, newTransferFromRepo(repoRes.created[i]))
	}
	for i := range repoRes.existing {
		res.Existing = append(res.Existing, CreateExisting{
			Index:        repoRes.existing[i].index,
			CreatedIndex: repoRes.existing[i].createdIndex,
		})
	}
	for i := range repoRes.failed {
		res.Failed = append(res.Failed, CreateFailure{
			Index: repoRes.failed[i].index,
			Key:   repoRes.failed[i].key,
			Msg:   repoRes.failed[i].msg,
		})
	}

	s.pubGroup.Go(ctx, res.Created)

	return res, nil
}

func (s Service) Close(ctx context.Context) error {
	return s.pubGroup.Wait(ctx)
}

func validateList(ids []*big.Int) []validation.FieldError {
	switch {
	case len(ids) == 0:
		return []validation.FieldError{validation.MissingIDs()}
	case len(ids) > MaxDataSize:
		return []validation.FieldError{validation.TooManyIDs(MaxDataSize)}
	}

	var vErrs []validation.FieldError
	for i := range ids {
		// A nil is no id at all, and is as unusable as one out of range: both
		// would panic on the way to the ledger.
		if ids[i] == nil {
			vErrs = append(vErrs, validation.NotAnInteger("id", "ID").AtIndex(i))
			continue
		}
		if fErr := validation.Uint128(ids[i], "id", "ID"); fErr != nil {
			vErrs = append(vErrs, fErr.AtIndex(i))
		}
	}
	return vErrs
}

func (s Service) List(ctx context.Context, ids []*big.Int) ([]Transfer, error) {
	logger := logging.LoggerFromContext(ctx)

	if vErrs := validateList(ids); vErrs != nil {
		logger.WarnContext(ctx, "invalid list transfers request", "errors", vErrs)
		return nil, validation.NewError(vErrs)
	}

	transfers, err := s.repo.list(ctx, ids)
	if err != nil {
		logger.ErrorContext(ctx, "error listing transfers", "error", err)
		return nil, fmt.Errorf("error listing transfers: %w", err)
	}

	ts := make([]Transfer, 0, len(transfers))
	for i := range transfers {
		ts = append(ts, newTransferFromRepo(transfers[i]))
	}

	return ts, nil
}

const defaultListLimit = 100

// AccountFilter selects the transfers touching a single account. AccountID is
// required; every other field is an optional filter that is skipped when it is
// zero, Limit falling back to defaultListLimit.
//
// Debits and Credits pick which side of a transfer the account has to be on.
// They are tri-state: naming neither asks for both, which is not the same as
// naming both as false. Reversed returns newest-first instead of the default
// chronological order.
type AccountFilter struct {
	AccountID    *big.Int
	UserData128  *big.Int
	Debits       *bool
	Credits      *bool
	UserData64   uint64
	UserData32   uint32
	Code         uint16
	TimestampMin uint64
	TimestampMax uint64
	Limit        uint32
	Reversed     bool
}

func (f AccountFilter) Validate() []validation.FieldError {
	var vErrs []validation.FieldError
	collect := func(fErr *validation.FieldError) {
		if fErr != nil {
			vErrs = append(vErrs, *fErr)
		}
	}

	if f.AccountID == nil || f.AccountID.Sign() == 0 {
		vErrs = append(vErrs, validation.Zero("id", "Account ID"))
	} else {
		collect(validation.Uint128(f.AccountID, "id", "Account ID"))
	}
	collect(validation.Uint128(f.UserData128, "user_data_128", "User data 128"))
	if f.Limit > MaxDataSize {
		vErrs = append(vErrs, validation.AboveMax("limit", "Limit", MaxDataSize))
	}

	return vErrs
}

func (f AccountFilter) withDefaults() AccountFilter {
	if f.Debits == nil && f.Credits == nil {
		debits, credits := true, true
		f.Debits, f.Credits = &debits, &credits
	}
	if f.Limit == 0 {
		f.Limit = defaultListLimit
	}
	return f
}

func (f AccountFilter) toRepo() accountFilter {
	return accountFilter{
		AccountID:    f.AccountID,
		UserData128:  f.UserData128,
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        f.Limit,
		Debits:       f.Debits != nil && *f.Debits,
		Credits:      f.Credits != nil && *f.Credits,
		Reversed:     f.Reversed,
	}
}

func (s Service) ListByAccount(ctx context.Context, f AccountFilter) ([]Transfer, error) {
	logger := logging.LoggerFromContext(ctx)

	if vErrs := f.Validate(); vErrs != nil {
		logger.WarnContext(ctx, "invalid list account transfers request", "errors", vErrs)
		return nil, validation.NewError(vErrs)
	}

	transfers, err := s.repo.listByAccount(ctx, f.withDefaults().toRepo())
	if err != nil {
		logger.ErrorContext(ctx, "error listing account transfers", "error", err)
		return nil, fmt.Errorf("error listing account transfers: %w", err)
	}

	ts := make([]Transfer, 0, len(transfers))
	for i := range transfers {
		ts = append(ts, newTransferFromRepo(transfers[i]))
	}

	return ts, nil
}

// QueryFilter selects transfers by their own fields, with no account
// involved. Limit is required; every other field is an optional filter that
// is skipped when it is zero, so a filter setting none of them matches every
// transfer. Reversed returns newest-first instead of the default
// chronological order.
type QueryFilter struct {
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

func (f QueryFilter) Validate() []validation.FieldError {
	var vErrs []validation.FieldError

	if fErr := validation.Uint128(f.UserData128, "user_data_128", "User data 128"); fErr != nil {
		vErrs = append(vErrs, *fErr)
	}
	if f.Limit > MaxDataSize {
		vErrs = append(vErrs, validation.AboveMax("limit", "Limit", MaxDataSize))
	}

	return vErrs
}

func (f QueryFilter) withDefaults() QueryFilter {
	if f.Limit == 0 {
		f.Limit = defaultListLimit
	}
	return f
}

func (f QueryFilter) toRepo() queryFilter {
	return queryFilter{
		UserData128:  f.UserData128,
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Ledger:       f.Ledger,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        f.Limit,
		Reversed:     f.Reversed,
	}
}

func (s Service) Query(ctx context.Context, f QueryFilter) ([]Transfer, error) {
	logger := logging.LoggerFromContext(ctx)

	if vErrs := f.Validate(); vErrs != nil {
		logger.WarnContext(ctx, "invalid query transfers request", "errors", vErrs)
		return nil, validation.NewError(vErrs)
	}

	transfers, err := s.repo.query(ctx, f.withDefaults().toRepo())
	if err != nil {
		logger.ErrorContext(ctx, "error querying transfers", "error", err)
		return nil, fmt.Errorf("error querying transfers: %w", err)
	}

	ts := make([]Transfer, 0, len(transfers))
	for i := range transfers {
		ts = append(ts, newTransferFromRepo(transfers[i]))
	}

	return ts, nil
}

type repo interface {
	create(context.Context, []transfer) (repoCreateResult, error)
	list(context.Context, []*big.Int) ([]transfer, error)
	listByAccount(context.Context, accountFilter) ([]transfer, error)
	query(context.Context, queryFilter) ([]transfer, error)
}

type publisher interface {
	Publish(context.Context, string, []byte) error
}
