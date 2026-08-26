package http

import (
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
)

func parseStrToBigInt(str string, fieldKey string, fieldName string) (*big.Int, *validationErr) {
	bigInt, ok := new(big.Int).SetString(str, 10)
	switch {
	case !ok:
		return bigInt, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("invalid_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be a base 10 unsigned integer.", fieldName),
		}
	case bigInt.BitLen() > 128:
		return bigInt, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("out_of_bounds_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be at most 128 bits.", fieldName),
		}
	case bigInt.Sign() < 0:
		return bigInt, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("negative_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should not be negative.", fieldName),
		}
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
		return 0, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("negative_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should not be negative.", fieldName),
		}
	}

	v, err := strconv.ParseUint(str, 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		return 0, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("out_of_bounds_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be at most 64 bits.", fieldName),
		}
	}
	if err != nil {
		return 0, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("invalid_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be a base 10 unsigned integer.", fieldName),
		}
	}
	return v, nil
}

// parseCreateTimestamp parses the optional timestamp of one create request
// item and checks it against that item's "imported" flag, which is the only
// thing the field is for: TigerBeetle takes the caller's timestamp when the
// flag is set and rejects a non-zero one when it is not.
func parseCreateTimestamp(raw *string, imported bool) (uint64, *validationErr) {
	var timestamp uint64
	if raw != nil {
		var vErr *validationErr
		if timestamp, vErr = parseStrToUint64(*raw, "timestamp", "Timestamp"); vErr != nil {
			return 0, vErr
		}
	}

	switch {
	case imported && timestamp == 0:
		return 0, &validationErr{
			Field: "timestamp",
			Key:   "missing_timestamp",
			Msg:   "Timestamp is required, and must not be zero, when the imported flag is set.",
		}
	case !imported && timestamp != 0:
		return 0, &validationErr{
			Field: "timestamp",
			Key:   "unexpected_timestamp",
			Msg:   "Timestamp may only be set when the imported flag is set.",
		}
	}

	return timestamp, nil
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
		return 0, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("invalid_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be a base 10 unsigned integer of at most %d bits.", fieldName, bitSize),
		}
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
		return false, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("invalid_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be a boolean.", fieldName),
		}
	}
	return v, nil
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
	TimestampMin uint64
	TimestampMax uint64
	UserData64   uint64
	Limit        uint32
	UserData32   uint32
	Code         uint16
	Debits       bool
	Credits      bool
	Reversed     bool
}

// parse validates every filter, reporting all the problems it finds rather
// than stopping at the first. maxLimit and defaultLimit are the caller's, so
// each endpoint is bound by the cap its own package enforces: a limit above
// maxLimit is rejected rather than silently capped, while an absent or zero
// one falls back to defaultLimit.
func (r byAccountRequest) parse(maxLimit uint64, defaultLimit uint64) (byAccountFilter, []validationErr) {
	var vErrs []validationErr
	collect := func(vErr *validationErr) {
		if vErr != nil {
			vErrs = append(vErrs, *vErr)
		}
	}

	accountID, vErr := parseStrToBigInt(strings.TrimSpace(r.AccountID), "id", "Account ID")
	collect(vErr)
	if vErr == nil && accountID.Sign() == 0 {
		collect(&validationErr{
			Field: "id",
			Key:   "zero_id",
			Msg:   "Account ID should not be zero.",
		})
	}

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
	// A timestamp_min above timestamp_max is left as-is: TigerBeetle answers
	// an unsatisfiable filter with an empty result, not an error.
	timestampMin, vErr := parseUintQuery(r.TimestampMin, 64, "timestamp_min", "Timestamp min")
	collect(vErr)
	timestampMax, vErr := parseUintQuery(r.TimestampMax, 64, "timestamp_max", "Timestamp max")
	collect(vErr)
	limit, vErr := parseUintQuery(r.Limit, 32, "limit", "Limit")
	collect(vErr)
	if vErr == nil && limit > maxLimit {
		collect(&validationErr{
			Field: "limit",
			Key:   "out_of_bounds_limit",
			Msg:   fmt.Sprintf("Limit should be at most %d.", maxLimit),
		})
	}
	if limit == 0 {
		limit = defaultLimit
	}

	debits, vErr := parseBoolQuery(r.Debits, "debits", "Debits")
	collect(vErr)
	credits, vErr := parseBoolQuery(r.Credits, "credits", "Credits")
	collect(vErr)
	reversed, vErr := parseBoolQuery(r.Reversed, "reversed", "Reversed")
	collect(vErr)

	// With neither side selected TigerBeetle matches nothing, so a caller that
	// named neither is taken to mean "both" rather than handed an unexplained
	// empty list. An empty value counts as not naming it at all.
	if r.Debits == "" && r.Credits == "" {
		debits, credits = true, true
	}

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

// parse validates every filter, reporting all the problems it finds rather
// than stopping at the first. maxLimit and defaultLimit are the caller's, so
// each endpoint is bound by the cap its own package enforces: a limit above
// maxLimit is rejected rather than silently capped, while an absent or zero
// one falls back to defaultLimit.
func (r queryRequest) parse(maxLimit uint64, defaultLimit uint64) (queryFilter, []validationErr) {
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
	// A timestamp_min above timestamp_max is left as-is: TigerBeetle answers
	// an unsatisfiable filter with an empty result, not an error.
	timestampMin, vErr := parseUintQuery(r.TimestampMin, 64, "timestamp_min", "Timestamp min")
	collect(vErr)
	timestampMax, vErr := parseUintQuery(r.TimestampMax, 64, "timestamp_max", "Timestamp max")
	collect(vErr)
	limit, vErr := parseUintQuery(r.Limit, 32, "limit", "Limit")
	collect(vErr)
	if vErr == nil && limit > maxLimit {
		collect(&validationErr{
			Field: "limit",
			Key:   "out_of_bounds_limit",
			Msg:   fmt.Sprintf("Limit should be at most %d.", maxLimit),
		})
	}
	if limit == 0 {
		limit = defaultLimit
	}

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
