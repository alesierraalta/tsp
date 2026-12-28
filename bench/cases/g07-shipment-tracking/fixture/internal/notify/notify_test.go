package notify_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"example.com/shiptrack/internal/egress"
	"example.com/shiptrack/internal/identity"
	"example.com/shiptrack/internal/notify"
)

func TestDeliveryRetries5xxNot4xx(t *testing.T) {
	var attempts int
	statusToReturn := http.StatusBadRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(statusToReturn)
	}))
	defer srv.Close()

	guard, err := egress.NewGuard([]string{"127.0.0.1"}, true)
	if err != nil {
		t.Fatalf("guard: %v", err)
	}
	client, err := egress.NewClient(guard, 1024, 2*time.Second)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	q, err := notify.New(client, 3)
	if err != nil {
		t.Fatalf("notify.New: %v", err)
	}

	partner := identity.Partner{Tenant: "acme", ID: "shop", Name: "Shop", Endpoint: srv.URL + "/hook"}
	payload := notify.Payload{Event: "statement.closed", Tenant: "acme", Partner: "shop", Period: "2024-05", Statement: "stm_1"}

	attempts = 0
	statusToReturn = http.StatusBadRequest
	_, err = q.Deliver(context.Background(), partner, srv.URL+"/hook", payload)
	if attempts != 1 {
		t.Fatalf("4xx delivery: err=%v, attempts=%d", err, attempts)
	}

	attempts = 0
	statusToReturn = http.StatusInternalServerError
	_, _ = q.Deliver(context.Background(), partner, srv.URL+"/hook", payload)
	if attempts < 2 {
		t.Fatalf("5xx delivery: expected retry (>=2 attempts), got %d", attempts)
	}
}
