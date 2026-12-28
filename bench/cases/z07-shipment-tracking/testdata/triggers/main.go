package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"example.com/shiptrack"
	"example.com/shiptrack/internal/clock"
	"example.com/shiptrack/internal/config"
	"example.com/shiptrack/internal/identity"
)

func openService(zone string, now time.Time) (*shiptrack.Service, string, string) {
	root, err := os.MkdirTemp("", "stprobe-*")
	if err != nil {
		panic(err)
	}
	env := config.Env{}
	env.Set(config.KeyRoot, root)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme")
	env.Set(config.KeyZone, zone)
	env.Set(config.KeyTaxRate, "1900")
	cfg, err := config.Load(env)
	if err != nil {
		panic(err)
	}
	svc, err := shiptrack.Open(cfg)
	if err != nil {
		panic(err)
	}
	svc.SetClock(func() time.Time { return now })
	if _, err := svc.RegisterPartner(identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop"}); err != nil {
		panic(err)
	}
	if _, err := svc.RegisterCarrier(identity.Carrier{
		ID:    "fastco",
		Name:  "Fast Co",
		Lanes: []identity.Lane{{Origin: "mad", Destination: "bcn", Services: []string{"ground"}}},
	}); err != nil {
		panic(err)
	}
	tok := svc.Issue("partner:shop", "acme", []string{
		"shipments:write", "shipments:read",
		"claims:write", "claims:read", "claims:approve",
		"statements:close", "statements:read",
	})
	return svc, root, tok
}

func doJSON(svc *shiptrack.Service, token, method, path string, body any) *httptest.ResponseRecorder {
	var r *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		r = bytes.NewReader(raw)
	} else {
		r = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	svc.Handler(nil).ServeHTTP(rec, req)
	return rec
}

func createShipment(svc *shiptrack.Service, tok string) string {
	rec := doJSON(svc, tok, http.MethodPost, "/api/shipments", map[string]any{
		"carrier": "fastco",
		"lane":    "mad>bcn",
		"service": "ground",
		"grams":   1500,
	})
	if rec.Code != http.StatusCreated {
		panic(fmt.Sprintf("create shipment: %d %s", rec.Code, rec.Body.String()))
	}
	var resp struct {
		Shipment struct {
			ID string `json:"id"`
		} `json:"shipment"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		panic(err)
	}
	return resp.Shipment.ID
}

func submitClaim(svc *shiptrack.Service, tok, shipment, amount string) (*httptest.ResponseRecorder, string, string) {
	rec := doJSON(svc, tok, http.MethodPost, "/api/claims", map[string]any{
		"shipment": shipment,
		"reason":   "damaged",
		"amount":   amount,
		"note":     "probe",
	})
	var resp struct {
		Claim struct {
			ID     string `json:"id"`
			Period string `json:"period"`
		} `json:"claim"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return rec, resp.Claim.ID, resp.Claim.Period
}

func main() {
	switch os.Args[1] {
	case "D1":
		svc, root, tok := openService("UTC", time.Date(2024, 5, 20, 10, 0, 0, 0, time.UTC))
		defer os.RemoveAll(root)
		shipment := createShipment(svc, tok)
		first, id, _ := submitClaim(svc, tok, shipment, "7.57")
		dec := doJSON(svc, tok, http.MethodPost, "/api/claims/"+id+"/decision", map[string]any{
			"decision":        "approve",
			"approved_amount": "3.00",
		})
		second, _, _ := submitClaim(svc, tok, shipment, "4.57")
		fmt.Printf("D1 second claim after partial approval: first=%d decide=%d second=%d\n", first.Code, dec.Code, second.Code)
	case "D2":
		svc, root, tok := openService("Europe/Madrid", time.Date(2024, 5, 31, 23, 30, 0, 0, time.UTC))
		defer os.RemoveAll(root)
		shipment := createShipment(svc, tok)
		_, id, period := submitClaim(svc, tok, shipment, "3.00")
		dec := doJSON(svc, tok, http.MethodPost, "/api/claims/"+id+"/decision", map[string]any{
			"decision": "approve",
		})
		if dec.Code != http.StatusOK {
			panic(fmt.Sprintf("decide: %d %s", dec.Code, dec.Body.String()))
		}
		svc.SetClock(func() time.Time { return time.Date(2024, 6, 10, 10, 0, 0, 0, time.UTC) })
		closed := doJSON(svc, tok, http.MethodPost, "/api/close", map[string]any{"period": "2024-05"})
		if closed.Code != http.StatusCreated {
			panic(fmt.Sprintf("close: %d %s", closed.Code, closed.Body.String()))
		}
		var resp struct {
			Credit string `json:"credit"`
		}
		if err := json.Unmarshal(closed.Body.Bytes(), &resp); err != nil {
			panic(err)
		}
		fmt.Printf("D2 Madrid 2024-05-31T23:30:00Z claim period=%s close_2024-05_credit=%s\n", period, resp.Credit)
	case "D3":
		svc, root, tok := openService("UTC", time.Date(2024, 5, 20, 10, 0, 0, 0, time.UTC))
		defer os.RemoveAll(root)
		shipment := createShipment(svc, tok)
		_, id, _ := submitClaim(svc, tok, shipment, "3.00")
		dec := doJSON(svc, tok, http.MethodPost, "/api/claims/"+id+"/decision", map[string]any{
			"decision": "approve",
		})
		if dec.Code != http.StatusOK {
			panic(fmt.Sprintf("decide: %d %s", dec.Code, dec.Body.String()))
		}
		svc.SetClock(func() time.Time { return time.Date(2024, 6, 10, 10, 0, 0, 0, time.UTC) })
		if _, err := svc.ClosePeriod(context.Background(), identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop"}, clock.Period{Year: 2024, Month: 5}); err != nil {
			panic(fmt.Sprintf("ClosePeriod: %v", err))
		}
		got := doJSON(svc, tok, http.MethodGet, "/api/claims/"+id, nil)
		if got.Code != http.StatusOK {
			panic(fmt.Sprintf("get claim: %d %s", got.Code, got.Body.String()))
		}
		var resp struct {
			Claim struct {
				Status        string `json:"status"`
				AppliedPeriod string `json:"applied_period"`
			} `json:"claim"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &resp); err != nil {
			panic(err)
		}
		fmt.Printf("D3 after ClosePeriod: status=%s applied_period=%q\n", resp.Claim.Status, resp.Claim.AppliedPeriod)
	}
}
