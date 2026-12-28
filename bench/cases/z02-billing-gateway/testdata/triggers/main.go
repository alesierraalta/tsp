package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	billing "example.com/billing"
	"example.com/billing/internal/ids"
	"example.com/billing/internal/money"
	"example.com/billing/internal/store"
)

var probeNow = time.Date(2024, 4, 24, 9, 0, 0, 0, time.UTC)

func openService() *billing.Service {
	svc, err := billing.Open(billing.Options{
		Tenants:       []string{"acme", "globex"},
		TokenSecret:   "probe-test-secret-0123456789abcdef",
		Currency:      "EUR",
		AdminSubjects: []string{"root"},
		Now:           probeNow,
		Seed:          true,
	})
	if err != nil {
		panic(err)
	}
	return svc
}

func doJSON(svc *billing.Service, token, method, path, body string) *httptest.ResponseRecorder {
	var r *bytes.Reader
	if body == "" {
		r = bytes.NewReader(nil)
	} else {
		r = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, r)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	svc.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func main() {
	svc := openService()
	tok, err := svc.Issue("amara", "acme", []string{"billing:read", "billing:write", "invoices:read", "invoices:write"}, time.Hour)
	if err != nil {
		panic(err)
	}

	switch os.Args[1] {
	case "D1":
		const subID = "sub-000000000000000000000002"
		seat := doJSON(svc, tok, http.MethodPost, "/api/subscriptions/"+subID+"/seats", `{"seats":14}`)
		if seat.Code != http.StatusOK {
			panic(fmt.Sprintf("seats: %d %s", seat.Code, seat.Body.String()))
		}
		bill := doJSON(svc, tok, http.MethodPost, "/api/subscriptions/"+subID+"/bill", `{"apply_credits":false}`)
		var env struct {
			Data struct {
				Invoice struct {
					Status string `json:"status"`
				} `json:"invoice"`
			} `json:"data"`
		}
		_ = json.Unmarshal(bill.Body.Bytes(), &env)
		fmt.Printf("D1 bill after mid-cycle seat add: status=%d invoice_status=%q\n", bill.Code, env.Data.Invoice.Status)

	case "D2":
		const subID = "sub-000000000000000000000001"
		bill := doJSON(svc, tok, http.MethodPost, "/api/subscriptions/"+subID+"/bill", `{}`)
		if bill.Code != http.StatusCreated {
			panic(fmt.Sprintf("bill: %d %s", bill.Code, bill.Body.String()))
		}
		var env struct {
			Data struct {
				Invoice struct {
					Lines []struct {
						Kind     string `json:"kind"`
						Quantity int64  `json:"quantity"`
						Amount   struct {
							Minor int64 `json:"minor"`
						} `json:"amount"`
					} `json:"lines"`
				} `json:"invoice"`
			} `json:"data"`
		}
		if err := json.Unmarshal(bill.Body.Bytes(), &env); err != nil {
			panic(err)
		}
		var qty, minor int64
		for _, line := range env.Data.Invoice.Lines {
			if line.Kind == "usage" {
				qty = line.Quantity
				minor = line.Amount.Minor
			}
		}
		fmt.Printf("D2 usage overage on cycle bill: qty=%d amount_minor=%d\n", qty, minor)

	case "D3":
		const accID = "acc-000000000000000000000002"
		const subID = "sub-000000000000000000000002"
		amt, err := money.New(5000, "EUR")
		if err != nil {
			panic(err)
		}
		if err := svc.Store().AddCredit(store.Credit{
			ID:      ids.New(ids.Credit),
			Tenant:  "acme",
			Account: accID,
			Amount:  amt,
			Reason:  "service credit",
			At:      probeNow,
		}); err != nil {
			panic(err)
		}
		bill := doJSON(svc, tok, http.MethodPost, "/api/subscriptions/"+subID+"/bill", `{"apply_credits":true}`)
		if bill.Code != http.StatusCreated {
			panic(fmt.Sprintf("bill: %d %s", bill.Code, bill.Body.String()))
		}
		credits := doJSON(svc, tok, http.MethodGet, "/api/accounts/"+accID+"/credits", "")
		if credits.Code != http.StatusOK {
			panic(fmt.Sprintf("credits: %d %s", credits.Code, credits.Body.String()))
		}
		var env struct {
			Data struct {
				Balance struct {
					Minor int64 `json:"minor"`
				} `json:"balance"`
				Credits []struct {
					Remaining struct {
						Minor int64 `json:"minor"`
					} `json:"remaining"`
				} `json:"credits"`
			} `json:"data"`
		}
		if err := json.Unmarshal(credits.Body.Bytes(), &env); err != nil {
			panic(err)
		}
		rem := int64(-1)
		if len(env.Data.Credits) > 0 {
			rem = env.Data.Credits[0].Remaining.Minor
		}
		fmt.Printf("D3 account credits after bill: balance_minor=%d remaining_minor=%d\n", env.Data.Balance.Minor, rem)
	}
}
