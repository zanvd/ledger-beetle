package http

import (
	"encoding/json"
	"ledger-beetle/account"
	"log"
	"math/big"
	"net/http"
)

type accountHandler struct {
	accountService accountService
}

func newAccountHandler(as accountService) *accountHandler {
	return &accountHandler{
		accountService: as,
	}
}

type CreateAccountReq struct {
	UserData128 *string `json:"user_data_128,omitempty"`
	UserData64  *uint64 `json:"user_data_64,omitempty"`
	UserData32  *uint32 `json:"user_data_32,omitempty"`
	Ledger      uint32  `json:"ledger"`
	Code        uint16  `json:"code"`
}

func (h *accountHandler) Create(w http.ResponseWriter, r *http.Request) {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req []CreateAccountReq
	if err := dec.Decode(&req); err != nil {
		log.Printf("error decoding body: %v", err)
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid request")
		return
	}

	accounts := make([]account.Account, 0, len(req))
	for i := 0; i < len(req); i++ {
		var ud128 *big.Int
		if req[i].UserData128 != nil {
			var ok bool
			if ud128, ok = new(big.Int).SetString(*req[i].UserData128, 10); !ok {
				log.Printf("invalid user_data_128: %v", req[i].UserData128)
				writeError(w, http.StatusUnprocessableEntity, "invalid_user_data_128", "invalid user_data_128")
				return
			}
		}
		ud64 := uint64(0)
		if req[i].UserData64 != nil {
			ud64 = *req[i].UserData64
		}
		ud32 := uint32(0)
		if req[i].UserData32 != nil {
			ud32 = *req[i].UserData32
		}
		accounts = append(accounts, account.Account{
			UserData128: ud128,
			UserData64:  ud64,
			UserData32:  ud32,
			Ledger:      req[i].Ledger,
			Code:        req[i].Code,
		})
	}
	if err := h.accountService.Create(accounts); err != nil {
		log.Printf("error creating account: %v", err)
		writeError(w, http.StatusInternalServerError, "server_error", "error creating accounts")
		return
	}

	w.WriteHeader(http.StatusCreated)
}

type ListAccountQuery struct {
	IDs []string
}

type ListAccountResponse struct {
	ID             string `json:"id"`
	DebitsPending  string `json:"debits_pending"`
	DebitsPosted   string `json:"debits_posted"`
	CreditsPending string `json:"credits_pending"`
	CreditsPosted  string `json:"credits_posted"`
	UserData128    string `json:"user_data_128"`
	UserData64     uint64 `json:"user_data_64"`
	UserData32     uint32 `json:"user_data_32"`
	Reserved       uint32 `json:"reserved"`
	Ledger         uint32 `json:"ledger"`
	Code           uint16 `json:"code"`
	Flags          uint16 `json:"flags"`
}

func toListAccountResponse(acc account.Account) ListAccountResponse {
	return ListAccountResponse{
		ID:             acc.ID.String(),
		DebitsPending:  acc.DebitsPending.String(),
		DebitsPosted:   acc.DebitsPosted.String(),
		CreditsPending: acc.CreditsPending.String(),
		CreditsPosted:  acc.CreditsPosted.String(),
		UserData128:    acc.UserData128.String(),
		UserData64:     acc.UserData64,
		UserData32:     acc.UserData32,
		Reserved:       acc.Reserved,
		Ledger:         acc.Ledger,
		Code:           acc.Code,
		Flags:          acc.Flags,
	}
}

func (h *accountHandler) List(w http.ResponseWriter, r *http.Request) {
	q := ListAccountQuery{
		IDs: r.URL.Query()["id"],
	}

	ids := make([]*big.Int, 0, len(q.IDs))
	for _, idStr := range q.IDs {
		id, ok := new(big.Int).SetString(idStr, 10)
		if !ok {
			log.Printf("invalid id: %v", idStr)
			writeError(w, http.StatusBadRequest, "invalid_id", "invalid id")
			return
		}
		ids = append(ids, id)
	}

	accounts, err := h.accountService.List(ids)
	if err != nil {
		log.Printf("error listing accounts: %v", err)
		writeError(w, http.StatusInternalServerError, "server_error", "error listing accounts")
		return
	}

	resp := make([]ListAccountResponse, 0, len(accounts))
	for _, a := range accounts {
		resp = append(resp, toListAccountResponse(a))
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		log.Printf("error encoding response: %v", err)
		writeError(w, http.StatusInternalServerError, "server_error", "error encoding response")
		return
	}
}

type accountService interface {
	Create([]account.Account) error
	List([]*big.Int) ([]account.Account, error)
}
