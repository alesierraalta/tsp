package releases

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/artifacts/internal/clock"
	"example.com/artifacts/internal/fetch"
	"example.com/artifacts/internal/netguard"
	"example.com/artifacts/internal/notify"
)

type stubDoer func(*http.Request) (*http.Response, error)

func (d stubDoer) Do(req *http.Request) (*http.Response, error) { return d(req) }

func intPtr(v int) *int { return &v }

func testDigest(ch string) string {
	return strings.Repeat(ch, 64)
}

func TestNormalizeChannel(t *testing.T) {
	got, err := NormalizeChannel("  Prod  ")
	if err != nil {
		t.Fatalf("NormalizeChannel returned error: %v", err)
	}
	if got != "prod" {
		t.Fatalf("got %q, want %q", got, "prod")
	}
	for _, bad := range []string{"", "1prod", "prod/v1", "prod..1", strings.Repeat("a", 33)} {
		if _, err := NormalizeChannel(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("NormalizeChannel(%q) = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestPromoteExpectedSeqAndDuplicate(t *testing.T) {
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	store, err := Open(clock.Fixed(now), 10)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	r1, err := store.Promote(PromoteRequest{
		Project: "ci", Channel: "Prod", ArtifactID: "art-1", Name: "app.tar",
		Digest: testDigest("1"), Bytes: 12, PromotedBy: "alice",
	})
	if err != nil {
		t.Fatalf("first promote: %v", err)
	}
	if r1.Seq != 1 || r1.Channel != "prod" {
		t.Fatalf("unexpected first release: %+v", r1)
	}

	// Promoting the same artifact at head is refused.
	_, err = store.Promote(PromoteRequest{
		Project: "ci", Channel: "prod", ArtifactID: "art-1", Name: "app.tar",
		Digest: testDigest("1"), Bytes: 12, PromotedBy: "alice",
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate promote err = %v, want ErrConflict", err)
	}

	// Matching expected_seq succeeds.
	r2, err := store.Promote(PromoteRequest{
		Project: "ci", Channel: "prod", ArtifactID: "art-2", Name: "app-v2.tar",
		Digest: testDigest("2"), Bytes: 24, PromotedBy: "bob", ExpectedSeq: intPtr(1),
	})
	if err != nil {
		t.Fatalf("second promote: %v", err)
	}
	if r2.Seq != 2 {
		t.Fatalf("seq = %d, want 2", r2.Seq)
	}

	// Stale expected_seq is refused.
	_, err = store.Promote(PromoteRequest{
		Project: "ci", Channel: "prod", ArtifactID: "art-3", Name: "app-v3.tar",
		Digest: testDigest("3"), Bytes: 36, PromotedBy: "carol", ExpectedSeq: intPtr(1),
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale expected_seq err = %v, want ErrConflict", err)
	}
}

func TestRollbackAndHistory(t *testing.T) {
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	store, err := Open(clock.Fixed(now), 10)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, err = store.Promote(PromoteRequest{
		Project: "ci", Channel: "staging", ArtifactID: "art-1", Name: "a.bin",
		Digest: testDigest("a"), Bytes: 10, PromotedBy: "alice",
	})
	if err != nil {
		t.Fatalf("promote art-1: %v", err)
	}
	if _, err := store.Rollback(RollbackRequest{Project: "ci", Channel: "staging", PromotedBy: "alice"}); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("rollback single entry err = %v, want ErrNoPrevious", err)
	}
	_, err = store.Promote(PromoteRequest{
		Project: "ci", Channel: "staging", ArtifactID: "art-2", Name: "b.bin",
		Digest: testDigest("b"), Bytes: 20, PromotedBy: "alice",
	})
	if err != nil {
		t.Fatalf("promote art-2: %v", err)
	}
	rb, err := store.Rollback(RollbackRequest{Project: "ci", Channel: "staging", PromotedBy: "ops", Note: "revert"})
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rb.Seq != 3 || rb.ArtifactID != "art-1" || rb.RolledBackFrom != 2 {
		t.Fatalf("unexpected rollback release: %+v", rb)
	}

	page, total, err := store.History("ci", "staging", 2)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if total != 3 || len(page) != 2 || page[0].Seq != 3 || page[1].Seq != 2 {
		t.Fatalf("unexpected history page=%+v total=%d", page, total)
	}
	active := store.ActiveIDs("ci")
	if !active["art-1"] || active["art-2"] {
		t.Fatalf("unexpected active set: %+v", active)
	}
}

func TestNotifyReleaseEvent(t *testing.T) {
	guard := netguard.New(netguard.NewAllowlist([]string{"hooks.example.com"}), func(string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	})
	var gotEvent string
	client := fetch.New(stubDoer(func(req *http.Request) (*http.Response, error) {
		gotEvent = req.Header.Get("X-Artifact-Event")
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(nil)), Header: make(http.Header)}, nil
	}))
	relay := notify.New(guard, client)
	relay.SetRetries(1, time.Millisecond)
	relay.SetSleep(func(time.Duration) {})
	subs := []notify.Subscription{{
		ID: "sub-1", Project: "ci", Endpoint: "https://hooks.example.com/hook",
		Secret: "webhook-secret-0123", Kinds: []string{KindPromoted}, Active: true,
	}}
	rel := Release{
		Seq: 1, Project: "ci", Channel: "prod", ArtifactID: "art-1", Name: "app.tar",
		Digest: testDigest("1"), Bytes: 12, PromotedBy: "alice",
		At: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC),
	}
	delivered, err := Notify(context.Background(), relay, subs, KindPromoted, rel)
	if err != nil || delivered != 1 || gotEvent != KindPromoted {
		t.Fatalf("Notify = (%d, %v), event=%q", delivered, err, gotEvent)
	}
}
