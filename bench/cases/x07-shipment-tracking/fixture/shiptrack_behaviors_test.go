package shiptrack_test

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"example.com/shiptrack"
	"example.com/shiptrack/internal/clock"
	"example.com/shiptrack/internal/config"
	"example.com/shiptrack/internal/identity"
)

func TestClosePeriodAppendsAuditEntry(t *testing.T) {
	d := openDeployment(t, "")
	status, _ := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
		"carrier": "fastco",
		"lane":    "mad>bcn",
		"service": "ground",
		"grams":   1500,
	}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("book shipment: status %d", status)
	}

	d.token = d.service.Issue("partner:shop", "acme", []string{"audit:read"})
	status, beforeBody := d.call(t, http.MethodGet, "/api/admin/audit", nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("audit before: status %d", status)
	}
	var before struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(beforeBody, &before); err != nil {
		t.Fatal(err)
	}

	d.service.SetClock(func() time.Time {
		return time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)
	})
	partner := identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop & Co <b>"}
	if _, err := d.service.ClosePeriod(context.Background(), partner, clock.Period{Year: 2024, Month: 5}); err != nil {
		t.Fatalf("ClosePeriod: %v", err)
	}

	status, afterBody := d.call(t, http.MethodGet, "/api/admin/audit", nil, "application/json")
	if status != http.StatusOK {
		t.Fatalf("audit after: status %d", status)
	}
	var after struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(afterBody, &after); err != nil {
		t.Fatal(err)
	}
	if len(after.Entries) != len(before.Entries)+1 {
		t.Fatalf("expected ClosePeriod to append 1 audit entry, got %d -> %d", len(before.Entries), len(after.Entries))
	}
}

func TestExportWithoutLimitRefusesAboveMaxExportCells(t *testing.T) {
	root := t.TempDir()
	env := config.Env{}
	env.Set(config.KeyRoot, root)
	env.Set(config.KeySecret, "0123456789abcdef0123456789abcdef")
	env.Set(config.KeyTenants, "acme")
	env.Set(config.KeyZone, "UTC")
	env.Set(config.KeyTaxRate, "1900")
	env.Set(config.KeyMaxNote, "256")
	env.Set(config.KeyMaxCells, "600")
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	service, err := shiptrack.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	service.SetClock(func() time.Time { return fixedNow })
	if _, err := service.RegisterPartner(identity.Partner{
		Tenant: "acme",
		ID:     "shop",
		Name:   "Shop",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RegisterCarrier(identity.Carrier{
		ID:   "fastco",
		Name: "Fast Co",
		Lanes: []identity.Lane{
			{Origin: "mad", Destination: "bcn", Services: []string{"ground"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(service.Handler(log.New(io.Discard, "", 0)))
	t.Cleanup(server.Close)
	d := &deployment{
		service: service,
		server:  server,
		token:   service.Issue("partner:shop", "acme", []string{"shipments:write", "events:write", "reports:read", "reports:export"}),
		now:     fixedNow,
	}
	status, createdBody := d.call(t, http.MethodPost, "/api/shipments", map[string]any{
		"carrier": "fastco",
		"lane":    "mad>bcn",
		"service": "ground",
		"grams":   1500,
	}, "application/json")
	if status != http.StatusCreated {
		t.Fatalf("book shipment: status %d", status)
	}
	var created struct {
		Shipment struct {
			ID string `json:"id"`
		} `json:"shipment"`
	}
	if err := json.Unmarshal(createdBody, &created); err != nil {
		t.Fatal(err)
	}
	events := make([]map[string]any, 0, 105)
	for i := 0; i < 105; i++ {
		events = append(events, map[string]any{
			"shipment":    created.Shipment.ID,
			"carrier":     "fastco",
			"origin":      "mad",
			"destination": "bcn",
			"service":     "ground",
			"kind":        "delivered",
			"at":          fixedNow.Format(time.RFC3339),
			"facility":    "mad-" + time.Duration(i).String(),
			"grams":       1500,
		})
	}
	status, _ = d.call(t, http.MethodPost, "/api/events", map[string]any{
		"count":  len(events),
		"events": events,
	}, "application/json")
	if status != http.StatusAccepted && status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("ingest events: status %d", status)
	}

	status, body := d.call(t, http.MethodGet, "/api/export/events-by-carrier.csv", nil, "")
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 Request Entity Too Large when export exceeds MaxExportCells, got %d: %s", status, body)
	}
}
