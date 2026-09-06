package httpsrv

import (
	"errors"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"ledger-beetle/validation"
)

// parseStrToBigInt reads a decimal string into a big.Int. Only the spelling is
// its business: how wide the value is allowed to be, and whether it may be
// negative, depends on the field it lands in and is checked where that field
// is understood (see validation.Uint128).
func parseStrToBigInt(str string, fieldKey string, fieldName string) (*big.Int, *validationErr) {
	bigInt, ok := new(big.Int).SetString(str, 10)
	if !ok {
		return bigInt, ptrTo(validation.NotAnInteger(fieldKey, fieldName))
	}
	return bigInt, nil
}

// parseStrToUint64 parses a decimal string into a uint64.
//
// Values this wide are carried as strings rather than JSON numbers on purpose:
// a TigerBeetle timestamp is nanoseconds since the Unix epoch, around 1.7e18,
// far past the 2^53 a JSON number is safely representable in, so a client that
// parses JSON numbers as doubles would silently round it.
func parseStrToUint64(str string, fieldKey string, fieldName string) (uint64, *validationErr) {
	// ParseUint rejects a leading minus as a syntax error, so the negative
	// case is separated out first to keep its key distinct.
	if strings.HasPrefix(str, "-") {
		return 0, ptrTo(validation.Negative(fieldKey, fieldName))
	}

	v, err := strconv.ParseUint(str, 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		return 0, ptrTo(validation.OutOfBoundsBits(fieldKey, fieldName, 64))
	}
	if err != nil {
		return 0, ptrTo(validation.NotAnInteger(fieldKey, fieldName))
	}
	return v, nil
}

func parseCreateTimestamp(raw *string) (uint64, *validationErr) {
	if raw == nil {
		return 0, nil
	}
	return parseStrToUint64(*raw, "timestamp", "Timestamp")
}

// parseUintQuery parses an optional unsigned integer query parameter. An
// absent (empty) value yields zero, which is how TigerBeetle spells "this
// filter is disabled", so omitting a parameter is not an error. bitSize
// bounds the value so the caller can narrow the result without truncating.
func parseUintQuery(raw string, bitSize int, fieldKey string, fieldName string) (uint64, *validationErr) {
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseUint(raw, 10, bitSize)
	if err != nil {
		return 0, ptrTo(validation.NotAnIntegerOfBits(fieldKey, fieldName, bitSize))
	}
	return v, nil
}

// parseBoolQuery parses an optional boolean query parameter, accepting the
// same spellings as strconv.ParseBool ("true"/"false", "1"/"0", ...). An
// absent (empty) value yields false without an error, so a caller can tell
// "not requested" apart from "explicitly disabled" by checking the raw
// string itself.
func parseBoolQuery(raw string, fieldKey string, fieldName string) (bool, *validationErr) {
	if raw == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, ptrTo(validation.NotABool(fieldKey, fieldName))
	}
	return v, nil
}

// parseOptionalBoolQuery parses a boolean query parameter a caller is allowed
// to leave out entirely, yielding nil for an absent one so "not requested" can
// be told apart from "explicitly disabled" further down.
func parseOptionalBoolQuery(raw string, fieldKey string, fieldName string) (*bool, *validationErr) {
	if raw == "" {
		return nil, nil
	}
	v, vErr := parseBoolQuery(raw, fieldKey, fieldName)
	if vErr != nil {
		return nil, vErr
	}
	return &v, nil
}

// parseIDListQuery parses a comma-separated list of ids from a query
// parameter, e.g. "1, 2,3". Empty entries (including an entirely empty or
// whitespace-only raw string) are skipped rather than rejected, so callers
// can distinguish "no ids provided" from "an id failed to parse" and report
// them with distinct error keys.
func parseIDListQuery(raw string) ([]*big.Int, *validationErr) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	ids := make([]*big.Int, 0, len(parts))
	for _, p := range parts {
		idStr := strings.TrimSpace(p)
		if idStr == "" {
			continue
		}
		id, vErr := parseStrToBigInt(idStr, "id", "ID")
		if vErr != nil {
			return nil, vErr
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// byAccountRequest holds the raw filter parameters of an endpoint that selects
// by a single account, which TigerBeetle spells the same way for an account's
// balances and its transfers. The two endpoints declare their own request
// types over this one so they keep distinct names without restating the
// parsing below.
type byAccountRequest struct {
	AccountID    string
	UserData128  string
	UserData64   string
	UserData32   string
	Code         string
	TimestampMin string
	TimestampMax string
	Limit        string
	Debits       string
	Credits      string
	Reversed     string
}

func newByAccountRequest(r *http.Request) byAccountRequest {
	q := r.URL.Query()
	return byAccountRequest{
		AccountID:    r.PathValue("id"),
		UserData128:  q.Get("user_data_128"),
		UserData64:   q.Get("user_data_64"),
		UserData32:   q.Get("user_data_32"),
		Code:         q.Get("code"),
		TimestampMin: q.Get("timestamp_min"),
		TimestampMax: q.Get("timestamp_max"),
		Limit:        q.Get("limit"),
		Debits:       q.Get("debits"),
		Credits:      q.Get("credits"),
		Reversed:     q.Get("reversed"),
	}
}

// byAccountFilter is a validated byAccountRequest, in the one shape both
// account-scoped endpoints share. Each endpoint maps it onto its own
// package's filter type, which is all that is left of the difference between
// them.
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

// parse reads every parameter, reporting all the malformed ones rather than
// stopping at the first. It only spells values out of strings: what counts as
// a usable filter — an id that is not zero, a limit within the ledger's cap,
// which side of the balance an unnamed one means — is the service's to say.
func (r byAccountRequest) parse() (byAccountFilter, []validationErr) {
	var vErrs []validationErr
	collect := func(vErr *validationErr) {
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}

	accountID, vErr := parseStrToBigInt(strings.TrimSpace(r.AccountID), "id", "Account ID")
	collect(vErr)

	// Left nil when absent: that reads as "filter disabled" downstream,
	// whereas parseStrToBigInt would report an empty string as malformed.
	var userData128 *big.Int
	if r.UserData128 != "" {
		userData128, vErr = parseStrToBigInt(r.UserData128, "user_data_128", "User data 128")
		collect(vErr)
	}

	userData64, vErr := parseUintQuery(r.UserData64, 64, "user_data_64", "User data 64")
	collect(vErr)
	userData32, vErr := parseUintQuery(r.UserData32, 32, "user_data_32", "User data 32")
	collect(vErr)
	code, vErr := parseUintQuery(r.Code, 16, "code", "Code")
	collect(vErr)
	timestampMin, vErr := parseUintQuery(r.TimestampMin, 64, "timestamp_min", "Timestamp min")
	collect(vErr)
	timestampMax, vErr := parseUintQuery(r.TimestampMax, 64, "timestamp_max", "Timestamp max")
	collect(vErr)
	limit, vErr := parseUintQuery(r.Limit, 32, "limit", "Limit")
	collect(vErr)

	// A side left out of the query is left nil rather than false, so the
	// service can tell "not named" from "explicitly off"; the two mean
	// different things to it.
	debits, vErr := parseOptionalBoolQuery(r.Debits, "debits", "Debits")
	collect(vErr)
	credits, vErr := parseOptionalBoolQuery(r.Credits, "credits", "Credits")
	collect(vErr)
	reversed, vErr := parseBoolQuery(r.Reversed, "reversed", "Reversed")
	collect(vErr)

	if vErrs != nil {
		return byAccountFilter{}, vErrs
	}

	return byAccountFilter{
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

// queryRequest holds the raw filter parameters of a query endpoint, which
// TigerBeetle spells the same way for accounts and transfers. The two
// endpoints declare their own request types over this one so they keep
// distinct names without restating the parsing below.
type queryRequest struct {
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

func newQueryRequest(r *http.Request) queryRequest {
	q := r.URL.Query()
	return queryRequest{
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

// queryFilter is a validated queryRequest, in the one shape both query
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

// parse reads every parameter, reporting all the malformed ones rather than
// stopping at the first.
func (r queryRequest) parse() (queryFilter, []validationErr) {
	var vErrs []validationErr
	collect := func(vErr *validationErr) {
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}

	// Left nil when absent: that reads as "filter disabled" downstream,
	// whereas parseStrToBigInt would report an empty string as malformed.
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
	timestampMin, vErr := parseUintQuery(r.TimestampMin, 64, "timestamp_min", "Timestamp min")
	collect(vErr)
	timestampMax, vErr := parseUintQuery(r.TimestampMax, 64, "timestamp_max", "Timestamp max")
	collect(vErr)
	limit, vErr := parseUintQuery(r.Limit, 32, "limit", "Limit")
	collect(vErr)

	reversed, vErr := parseBoolQuery(r.Reversed, "reversed", "Reversed")
	collect(vErr)

	if vErrs != nil {
		return queryFilter{}, vErrs
	}

	return queryFilter{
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
