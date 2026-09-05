package grpcsrv

import (
	"math"
	"math/big"
	"strings"

	"ledger-beetle/account"
	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/transfer"
	"ledger-beetle/validation"
)

func parseBigInt(str string, fieldKey string, fieldName string) (*big.Int, *validation.FieldError) {
	bigInt, ok := new(big.Int).SetString(str, 10)
	if !ok {
		fErr := validation.NotAnInteger(fieldKey, fieldName)
		return nil, &fErr
	}
	return bigInt, nil
}

// parseCode narrows a code field to the uint16 the ledger holds it as.
// Protobuf has no 16-bit integer type, so code travels as a uint32 and a value
// too wide to fit has to be refused here.
func parseCode(v uint32, fieldKey string, fieldName string) (uint16, *validation.FieldError) {
	if v > math.MaxUint16 {
		fErr := validation.OutOfBoundsBits(fieldKey, fieldName, 16)
		return 0, &fErr
	}
	return uint16(v), nil
}

// copyBoolPtr copies a tri-state filter flag out of a request message, so the
// filter handed to the service does not alias memory the gRPC runtime owns.
func copyBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func newProtoAccount(a account.Account) *ledgerv1.Account {
	return &ledgerv1.Account{
		Id:             a.ID.String(),
		DebitsPending:  a.DebitsPending.String(),
		DebitsPosted:   a.DebitsPosted.String(),
		CreditsPending: a.CreditsPending.String(),
		CreditsPosted:  a.CreditsPosted.String(),
		UserData_128:   a.UserData128.String(),
		UserData_64:    a.UserData64,
		UserData_32:    a.UserData32,
		Reserved:       a.Reserved,
		Ledger:         a.Ledger,
		Code:           uint32(a.Code),
		Flags:          newProtoAccountFlags(a.Flags),
		Timestamp:      a.Timestamp,
	}
}

func newProtoAccountBalance(b account.Balance) *ledgerv1.AccountBalance {
	return &ledgerv1.AccountBalance{
		DebitsPending:  b.DebitsPending.String(),
		DebitsPosted:   b.DebitsPosted.String(),
		CreditsPending: b.CreditsPending.String(),
		CreditsPosted:  b.CreditsPosted.String(),
		Timestamp:      b.Timestamp,
	}
}

func newProtoTransfer(t transfer.Transfer) *ledgerv1.Transfer {
	return &ledgerv1.Transfer{
		Id:              t.ID.String(),
		DebitAccountId:  t.DebitAccountID.String(),
		CreditAccountId: t.CreditAccountID.String(),
		Amount:          t.Amount.String(),
		PendingId:       t.PendingID.String(),
		UserData_128:    t.UserData128.String(),
		UserData_64:     t.UserData64,
		UserData_32:     t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            uint32(t.Code),
		Flags:           newProtoTransferFlags(t.Flags),
		Timestamp:       t.Timestamp,
	}
}

func newProtoAccountExisting(es []account.CreateExisting) []*ledgerv1.CreateExisting {
	existing := make([]*ledgerv1.CreateExisting, 0, len(es))
	for i := range es {
		existing = append(existing, &ledgerv1.CreateExisting{
			Index:        int32(es[i].Index),
			CreatedIndex: int32(es[i].CreatedIndex),
		})
	}
	return existing
}

func newProtoAccountFailures(fs []account.CreateFailure) []*ledgerv1.CreateFailure {
	failed := make([]*ledgerv1.CreateFailure, 0, len(fs))
	for i := range fs {
		failed = append(failed, &ledgerv1.CreateFailure{
			Index:   int32(fs[i].Index),
			Key:     fs[i].Key,
			Message: fs[i].Msg,
		})
	}
	return failed
}

func newProtoCreateAccountsResponse(res account.CreateResult) *ledgerv1.CreateAccountsResponse {
	created := make([]*ledgerv1.Account, 0, len(res.Created))
	for i := range res.Created {
		created = append(created, newProtoAccount(res.Created[i]))
	}

	return &ledgerv1.CreateAccountsResponse{
		Created:  created,
		Existing: newProtoAccountExisting(res.Existing),
		Failed:   newProtoAccountFailures(res.Failed),
	}
}

func newProtoTransferExisting(es []transfer.CreateExisting) []*ledgerv1.CreateExisting {
	existing := make([]*ledgerv1.CreateExisting, 0, len(es))
	for i := range es {
		existing = append(existing, &ledgerv1.CreateExisting{
			Index:        int32(es[i].Index),
			CreatedIndex: int32(es[i].CreatedIndex),
		})
	}
	return existing
}

func newProtoTransferFailures(fs []transfer.CreateFailure) []*ledgerv1.CreateFailure {
	failed := make([]*ledgerv1.CreateFailure, 0, len(fs))
	for i := range fs {
		failed = append(failed, &ledgerv1.CreateFailure{
			Index:   int32(fs[i].Index),
			Key:     fs[i].Key,
			Message: fs[i].Msg,
		})
	}
	return failed
}

func newProtoCreateTransfersResponse(res transfer.CreateResult) *ledgerv1.CreateTransfersResponse {
	created := make([]*ledgerv1.Transfer, 0, len(res.Created))
	for i := range res.Created {
		created = append(created, newProtoTransfer(res.Created[i]))
	}

	return &ledgerv1.CreateTransfersResponse{
		Created:  created,
		Existing: newProtoTransferExisting(res.Existing),
		Failed:   newProtoTransferFailures(res.Failed),
	}
}

// newAccountFromProto reads one account of a create request, reporting every
// malformed field rather than stopping at the first. It only spells values out
// of the wire types: whether the account is one the ledger will accept is the
// service's to say.
//
// The returned errors carry no batch index; the caller knows the account's
// position in the request and attributes them with validation.FieldError.AtIndex.
func newAccountFromProto(a *ledgerv1.CreateAccount) (account.Account, []validation.FieldError) {
	if a == nil {
		a = &ledgerv1.CreateAccount{}
	}

	var vErrs []validation.FieldError
	collect := func(fErr *validation.FieldError) {
		if fErr != nil {
			vErrs = append(vErrs, *fErr)
		}
	}

	// Left nil when the caller omitted it, which is what asks the server to
	// generate one — so the field is read directly rather than through its
	// getter, which cannot tell an omitted ID from an empty one.
	var id *big.Int
	if a.Id != nil {
		var fErr *validation.FieldError
		id, fErr = parseBigInt(*a.Id, "id", "ID")
		collect(fErr)
	}
	var userData128 *big.Int
	if a.UserData_128 != nil {
		var fErr *validation.FieldError
		userData128, fErr = parseBigInt(*a.UserData_128, "user_data_128", "User data 128")
		collect(fErr)
	}

	code, fErr := parseCode(a.GetCode(), "code", "Code")
	collect(fErr)

	return account.Account{
		ID:          id,
		UserData128: userData128,
		UserData64:  a.GetUserData_64(),
		UserData32:  a.GetUserData_32(),
		Ledger:      a.GetLedger(),
		Code:        code,
		Flags:       accountFlagsFromProto(a.GetFlags()),
		Timestamp:   a.GetTimestamp(),
	}, vErrs
}

func newTransferFromProto(t *ledgerv1.CreateTransfer) (transfer.Transfer, []validation.FieldError) {
	if t == nil {
		t = &ledgerv1.CreateTransfer{}
	}

	var vErrs []validation.FieldError
	collect := func(fErr *validation.FieldError) {
		if fErr != nil {
			vErrs = append(vErrs, *fErr)
		}
	}
	parseOptional := func(raw *string, fieldKey string, fieldName string) *big.Int {
		if raw == nil {
			return nil
		}
		v, fErr := parseBigInt(*raw, fieldKey, fieldName)
		collect(fErr)
		return v
	}

	id := parseOptional(t.Id, "id", "ID")
	debitAccountID := parseOptional(t.DebitAccountId, "debit_account_id", "Debit account ID")
	creditAccountID := parseOptional(t.CreditAccountId, "credit_account_id", "Credit account ID")
	amount := parseOptional(t.Amount, "amount", "Amount")
	pendingID := parseOptional(t.PendingId, "pending_id", "Pending ID")
	userData128 := parseOptional(t.UserData_128, "user_data_128", "User data 128")

	code, fErr := parseCode(t.GetCode(), "code", "Code")
	collect(fErr)

	return transfer.Transfer{
		ID:              id,
		DebitAccountID:  debitAccountID,
		CreditAccountID: creditAccountID,
		Amount:          amount,
		PendingID:       pendingID,
		UserData128:     userData128,
		UserData64:      t.GetUserData_64(),
		UserData32:      t.GetUserData_32(),
		Timeout:         t.GetTimeout(),
		Ledger:          t.GetLedger(),
		Code:            code,
		Flags:           transferFlagsFromProto(t.GetFlags()),
		Timestamp:       t.GetTimestamp(),
	}, vErrs
}

// newIDsFromProto reads a repeated ID field into big.Ints. Empty entries are
// skipped rather than rejected, so a request carrying no usable ID reaches the
// service as a missing-id error rather than a malformed one.
//
// One unusable ID is enough to make the whole list unanswerable, so parsing
// stops at the first rather than collecting them all.
func newIDsFromProto(raw []string) ([]*big.Int, *validation.FieldError) {
	ids := make([]*big.Int, 0, len(raw))
	for _, r := range raw {
		idStr := strings.TrimSpace(r)
		if idStr == "" {
			continue
		}

		id, fErr := parseBigInt(idStr, "id", "ID")
		if fErr != nil {
			return nil, fErr
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// byAccountFilter is a validated ledgerv1.AccountFilter, in the one shape both
// account-scoped endpoints share. Each endpoint maps it onto its own package's
// filter type, which is all that is left of the difference between them.
type byAccountFilter struct {
	AccountID    *big.Int
	UserData128  *big.Int
	Debits       *bool
	Credits      *bool
	TimestampMin uint64
	TimestampMax uint64
	UserData64   uint64
	Limit        uint32
	UserData32   uint32
	Code         uint16
	Reversed     bool
}

func newByAccountFilterFromProto(f *ledgerv1.AccountFilter) (byAccountFilter, []validation.FieldError) {
	if f == nil {
		f = &ledgerv1.AccountFilter{}
	}

	var vErrs []validation.FieldError
	collect := func(fErr *validation.FieldError) {
		if fErr != nil {
			vErrs = append(vErrs, *fErr)
		}
	}

	accountID, fErr := parseBigInt(strings.TrimSpace(f.GetAccountId()), "id", "Account ID")
	collect(fErr)

	// Left nil when absent: that reads as "filter disabled" downstream,
	// whereas parseBigInt would report an empty string as malformed.
	var userData128 *big.Int
	if f.GetUserData_128() != "" {
		userData128, fErr = parseBigInt(f.GetUserData_128(), "user_data_128", "User data 128")
		collect(fErr)
	}

	code, fErr := parseCode(f.GetCode(), "code", "Code")
	collect(fErr)

	if vErrs != nil {
		return byAccountFilter{}, vErrs
	}

	return byAccountFilter{
		AccountID:    accountID,
		UserData128:  userData128,
		TimestampMin: f.GetTimestampMin(),
		TimestampMax: f.GetTimestampMax(),
		UserData64:   f.GetUserData_64(),
		Limit:        f.GetLimit(),
		UserData32:   f.GetUserData_32(),
		Code:         code,
		// A side left out of the request stays nil rather than false, so the
		// service can tell "not named" from "explicitly off"; the two mean
		// different things to it. The getters cannot make that distinction,
		// so the fields are read directly.
		Debits:   copyBoolPtr(f.Debits),
		Credits:  copyBoolPtr(f.Credits),
		Reversed: f.GetReversed(),
	}, nil
}

func newBalanceFilterFromProto(pf *ledgerv1.AccountFilter) (account.BalanceFilter, []validation.FieldError) {
	f, vErrs := newByAccountFilterFromProto(pf)
	if vErrs != nil {
		return account.BalanceFilter{}, vErrs
	}

	return account.BalanceFilter{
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

func newTransferAccountFilterFromProto(pf *ledgerv1.AccountFilter) (transfer.AccountFilter, []validation.FieldError) {
	f, vErrs := newByAccountFilterFromProto(pf)
	if vErrs != nil {
		return transfer.AccountFilter{}, vErrs
	}

	return transfer.AccountFilter{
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

// queryFilter is a validated ledgerv1.QueryFilter, in the one shape both query
// endpoints share. Each endpoint maps it onto its own package's filter type,
// which is all that is left of the difference between them.
type queryFilter struct {
	UserData128  *big.Int
	TimestampMin uint64
	TimestampMax uint64
	UserData64   uint64
	Ledger       uint32
	Limit        uint32
	UserData32   uint32
	Code         uint16
	Reversed     bool
}

func newQueryFilterFromProto(f *ledgerv1.QueryFilter) (queryFilter, []validation.FieldError) {
	if f == nil {
		f = &ledgerv1.QueryFilter{}
	}

	var vErrs []validation.FieldError
	collect := func(fErr *validation.FieldError) {
		if fErr != nil {
			vErrs = append(vErrs, *fErr)
		}
	}

	// Left nil when absent: that reads as "filter disabled" downstream,
	// whereas parseBigInt would report an empty string as malformed.
	var userData128 *big.Int
	var fErr *validation.FieldError
	if f.GetUserData_128() != "" {
		userData128, fErr = parseBigInt(f.GetUserData_128(), "user_data_128", "User data 128")
		collect(fErr)
	}

	code, fErr := parseCode(f.GetCode(), "code", "Code")
	collect(fErr)

	if vErrs != nil {
		return queryFilter{}, vErrs
	}

	return queryFilter{
		UserData128:  userData128,
		TimestampMin: f.GetTimestampMin(),
		TimestampMax: f.GetTimestampMax(),
		UserData64:   f.GetUserData_64(),
		Ledger:       f.GetLedger(),
		Limit:        f.GetLimit(),
		UserData32:   f.GetUserData_32(),
		Code:         code,
		Reversed:     f.GetReversed(),
	}, nil
}

func newAccountQueryFilterFromProto(pf *ledgerv1.QueryFilter) (account.QueryFilter, []validation.FieldError) {
	f, vErrs := newQueryFilterFromProto(pf)
	if vErrs != nil {
		return account.QueryFilter{}, vErrs
	}

	return account.QueryFilter{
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

func newTransferQueryFilterFromProto(pf *ledgerv1.QueryFilter) (transfer.QueryFilter, []validation.FieldError) {
	f, vErrs := newQueryFilterFromProto(pf)
	if vErrs != nil {
		return transfer.QueryFilter{}, vErrs
	}

	return transfer.QueryFilter{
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
