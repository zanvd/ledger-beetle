package httpsrv

import "net/http"

type DocRoute struct {
	Method    string
	Path      string
	Tag       string
	Summary   string
	Req       any
	Responses []DocResponse
}

type DocResponse struct {
	Status      int
	Description string
	Body        any
	TextPlain   bool
}

// idListParams documents the lookup-by-id parameter shared by GET /account and GET /transfer.
type idListParams struct {
	IDs string `query:"id" description:"Comma-separated list of IDs, each a 128-bit unsigned integer as a decimal string. Whitespace around entries is ignored and empty entries are skipped, so \"1, 2,3\" is three IDs and \"\" is none." example:"1,2,3"`
}

// queryParams documents the filter parameters of the two /query endpoints.
// Every parameter is optional; omitting one disables that filter, which for
// the numeric ones is the same as passing zero.
type queryParams struct {
	UserData128  string `query:"user_data_128" description:"Match this caller-defined 128-bit value, as a decimal string. Omit or 0 to disable." example:"0"`
	UserData64   uint64 `query:"user_data_64" description:"Match this caller-defined 64-bit value. Omit or 0 to disable."`
	UserData32   uint32 `query:"user_data_32" description:"Match this caller-defined 32-bit value. Omit or 0 to disable."`
	Ledger       uint32 `query:"ledger" description:"Match this ledger. Omit or 0 to disable." example:"1"`
	Code         uint16 `query:"code" description:"Match this caller-defined type code. Omit or 0 to disable." example:"100"`
	TimestampMin string `query:"timestamp_min" description:"Inclusive lower bound on the commit timestamp, in nanoseconds since the Unix epoch, as a decimal string. Timestamps exceed 2^53, so they are not safe as JSON numbers." example:"1700000000000000000"`
	TimestampMax string `query:"timestamp_max" description:"Inclusive upper bound on the commit timestamp, same encoding as timestamp_min."`
	Limit        uint32 `query:"limit" description:"Maximum number of results. Bounded by the ledger's own cap; omitted or 0 falls back to the service default." example:"100"`
	Reversed     bool   `query:"reversed" description:"Return results newest-first instead of the chronological default."`
}

// byAccountParams documents the parameters of the two account-scoped endpoints,
// GET /account/{id}/balance and GET /account/{id}/transfer.
type byAccountParams struct {
	AccountID    string `path:"id" description:"Account to select by, a 128-bit unsigned integer as a decimal string. Required and must be non-zero." example:"1"`
	UserData128  string `query:"user_data_128" description:"Match this caller-defined 128-bit value, as a decimal string. Omit or 0 to disable." example:"0"`
	UserData64   uint64 `query:"user_data_64" description:"Match this caller-defined 64-bit value. Omit or 0 to disable."`
	UserData32   uint32 `query:"user_data_32" description:"Match this caller-defined 32-bit value. Omit or 0 to disable."`
	Code         uint16 `query:"code" description:"Match this caller-defined type code. Omit or 0 to disable." example:"100"`
	TimestampMin string `query:"timestamp_min" description:"Inclusive lower bound on the commit timestamp, in nanoseconds since the Unix epoch, as a decimal string." example:"1700000000000000000"`
	TimestampMax string `query:"timestamp_max" description:"Inclusive upper bound on the commit timestamp, same encoding as timestamp_min."`
	Limit        uint32 `query:"limit" description:"Maximum number of results. Bounded by the ledger's own cap; omitted or 0 falls back to the service default." example:"100"`
	Debits       bool   `query:"debits" description:"Select the account's debit side. Tri-state: naming neither debits nor credits asks for both, which is not the same as naming both as false."`
	Credits      bool   `query:"credits" description:"Select the account's credit side. Tri-state: naming neither debits nor credits asks for both, which is not the same as naming both as false."`
	Reversed     bool   `query:"reversed" description:"Return results newest-first instead of the chronological default."`
}

type healthCheckResponse struct {
	Code int            `json:"code" description:"Repeat of the HTTP status code."`
	Data HealthResponse `json:"data"`
}

type accountListResponse struct {
	Code int       `json:"code" description:"Repeat of the HTTP status code."`
	Data []Account `json:"data"`
}

type accountBalanceListResponse struct {
	Code int              `json:"code" description:"Repeat of the HTTP status code."`
	Data []AccountBalance `json:"data"`
}

type accountCreateResponse struct {
	Code int                 `json:"code" description:"Repeat of the HTTP status code."`
	Data AccountCreateResult `json:"data"`
}

type transferListResponse struct {
	Code int        `json:"code" description:"Repeat of the HTTP status code."`
	Data []Transfer `json:"data"`
}

type transferCreateResponse struct {
	Code int                  `json:"code" description:"Repeat of the HTTP status code."`
	Data TransferCreateResult `json:"data"`
}

const (
	tagAccount  = "Account"
	tagTransfer = "Transfer"
	tagHealth   = "Health"
)

type DocTag struct {
	Name        string
	Description string
}

func DocTags() []DocTag {
	return []DocTag{
		{tagAccount, "Creating, looking up and querying accounts, and reading their balance history."},
		{tagTransfer, "Creating, looking up and querying transfers, including the transfers touching one account."},
		{tagHealth, "Liveness and drain status, for load balancers and orchestrators."},
	}
}

func errServerShutDown() DocResponse {
	return DocResponse{
		Status:      http.StatusServiceUnavailable,
		Description: "The server is draining and refused the request. Key: server_shut_down.",
		Body:        new(errorBody),
	}
}

func errServer() DocResponse {
	return DocResponse{
		Status:      http.StatusInternalServerError,
		Description: "Something went wrong on the server. Key: server_error. Answered as text/plain instead of JSON in the two fallback cases - an error the handler did not classify, and a failure to encode the response body itself.",
		Body:        new(errorBody),
		TextPlain:   true,
	}
}

func errValidation() DocResponse {
	return DocResponse{
		Status:      http.StatusUnprocessableEntity,
		Description: "The request was well-formed but failed validation. Key: validation_error; validation_errors names every field at fault, so one response reports them all rather than only the first.",
		Body:        new(errorBody),
	}
}

func errInvalidBody() DocResponse {
	return DocResponse{
		Status:      http.StatusBadRequest,
		Description: "The request body is not a JSON array of the expected shape, or carries an unknown field. Key: invalid_request.",
		Body:        new(errorBody),
	}
}

func errInvalidIDList() DocResponse {
	return DocResponse{
		Status:      http.StatusBadRequest,
		Description: "The ID parameter could not be read, or named an ID the ledger will not accept. The IDs arrive as one comma-separated parameter rather than as a body, so there is nothing to attribute a per-field error to and the single thing wrong with the list is reported instead of the 422 list the filter endpoints answer with.",
		Body:        new(errorBody),
	}
}

func DocRoutes() []DocRoute {
	return []DocRoute{
		{
			Method:  http.MethodGet,
			Path:    "/health",
			Tag:     tagHealth,
			Summary: "Report whether the server is accepting requests",
			Responses: []DocResponse{
				{Status: http.StatusOK, Description: "The server is accepting requests.", Body: new(healthCheckResponse)},
				{Status: http.StatusServiceUnavailable, Description: "The server is draining. It keeps answering health checks while in-flight requests finish, so a load balancer learns to take it out of rotation from the check itself rather than from the generic error every other route answers with.", Body: new(healthCheckResponse)},
				{Status: http.StatusInternalServerError, Description: "The response could not be encoded. Answered as text/plain; this route never produces a JSON error body.", TextPlain: true},
			},
		},
		{
			Method:  http.MethodPost,
			Path:    "/account",
			Tag:     tagAccount,
			Summary: "Create accounts",
			Req:     []AccountCreateRequest{},
			Responses: []DocResponse{
				{Status: http.StatusCreated, Description: "The request was submitted to the ledger. Every request index appears in exactly one of created or failed; existing names the ones that already existed with exactly the fields submitted, which is how a recognised retry looks. A 201 does not mean every account was created - check failed.", Body: new(accountCreateResponse)},
				errInvalidBody(),
				errValidation(),
				errServer(),
				errServerShutDown(),
			},
		},
		{
			Method:  http.MethodGet,
			Path:    "/account",
			Tag:     tagAccount,
			Summary: "Look up accounts by ID",
			Req:     new(idListParams),
			Responses: []DocResponse{
				{Status: http.StatusOK, Description: "The accounts that were found. IDs that match nothing are omitted rather than reported, so a shorter list than was asked for is not an error.", Body: new(accountListResponse)},
				errInvalidIDList(),
				errServer(),
				errServerShutDown(),
			},
		},
		{
			Method:  http.MethodGet,
			Path:    "/account/query",
			Tag:     tagAccount,
			Summary: "Query accounts by filter",
			Req:     new(queryParams),
			Responses: []DocResponse{
				{Status: http.StatusOK, Description: "The accounts matching the filter.", Body: new(accountListResponse)},
				errValidation(),
				errServer(),
				errServerShutDown(),
			},
		},
		{
			Method:  http.MethodGet,
			Path:    "/account/{id}/balance",
			Tag:     tagAccount,
			Summary: "List an account's historical balances",
			Req:     new(byAccountParams),
			Responses: []DocResponse{
				{Status: http.StatusOK, Description: "The account's balance snapshots, each reflecting its state immediately after the transfer at that timestamp. Only accounts created with the history flag retain these; an account created without it has none and the list comes back empty rather than as an error.", Body: new(accountBalanceListResponse)},
				errValidation(),
				errServer(),
				errServerShutDown(),
			},
		},
		{
			Method:  http.MethodPost,
			Path:    "/transfer",
			Tag:     tagTransfer,
			Summary: "Create transfers",
			Req:     []TransferCreateRequest{},
			Responses: []DocResponse{
				{Status: http.StatusCreated, Description: "The request was submitted to the ledger. Every request index appears in exactly one of created or failed; existing names the ones that already existed with exactly the fields submitted, which is how a recognised retry looks. A 201 does not mean every transfer moved - check failed.", Body: new(transferCreateResponse)},
				errInvalidBody(),
				errValidation(),
				errServer(),
				errServerShutDown(),
			},
		},
		{
			Method:  http.MethodGet,
			Path:    "/transfer",
			Tag:     tagTransfer,
			Summary: "Look up transfers by ID",
			Req:     new(idListParams),
			Responses: []DocResponse{
				{Status: http.StatusOK, Description: "The transfers that were found. IDs that match nothing are omitted rather than reported, so a shorter list than was asked for is not an error.", Body: new(transferListResponse)},
				errInvalidIDList(),
				errServer(),
				errServerShutDown(),
			},
		},
		{
			Method:  http.MethodGet,
			Path:    "/transfer/query",
			Tag:     tagTransfer,
			Summary: "Query transfers by filter",
			Req:     new(queryParams),
			Responses: []DocResponse{
				{Status: http.StatusOK, Description: "The transfers matching the filter.", Body: new(transferListResponse)},
				errValidation(),
				errServer(),
				errServerShutDown(),
			},
		},
		{
			Method:  http.MethodGet,
			Path:    "/account/{id}/transfer",
			Tag:     tagTransfer,
			Summary: "List an account's transfers",
			Req:     new(byAccountParams),
			Responses: []DocResponse{
				{Status: http.StatusOK, Description: "The transfers touching the account, filtered as asked.", Body: new(transferListResponse)},
				errValidation(),
				errServer(),
				errServerShutDown(),
			},
		},
	}
}
