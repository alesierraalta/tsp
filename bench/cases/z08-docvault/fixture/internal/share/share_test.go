package share_test

import (
	"errors"
	"testing"
	"time"

	"example.com/docvault/internal/share"
)

func newClock() (func() time.Time, *time.Time) {
	now := time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)
	return func() time.Time { return now }, &now
}

func TestCreateAndRedeemRoundTrip(t *testing.T) {
	clk, _ := newClock()
	st := share.NewStore(clk)
	sh, err := st.Create(share.CreateInput{
		DocID:         "doc-000001",
		DocKey:        "documents/report.txt",
		Tenant:        "acme",
		CreatedBy:     "amara",
		Label:         "Q1 draft",
		TTL:           2 * time.Hour,
		MaxUses:       2,
		AllowDownload: true,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if sh.Token == "" {
		t.Fatal("create did not return a token")
	}

	got, err := st.Get(sh.ID, "acme")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Token != "" {
		t.Fatalf("get exposed the raw token: %q", got.Token)
	}

	used, err := st.Redeem(sh.Token, share.AccessView)
	if err != nil {
		t.Fatalf("redeem view: %v", err)
	}
	if used.Uses != 1 || used.RemainingUses() != 1 {
		t.Fatalf("unexpected uses after redeem: %+v", used)
	}

	if _, err := st.Redeem(sh.Token, share.AccessDownload); err != nil {
		t.Fatalf("redeem download: %v", err)
	}
	if _, err := st.Redeem(sh.Token, share.AccessView); !errors.Is(err, share.ErrExhausted) {
		t.Fatalf("third redeem: err = %v, want ErrExhausted", err)
	}
}

func TestCreateAppliesDefaultsAndRejectsInvalidInput(t *testing.T) {
	clk, now := newClock()
	st := share.NewStore(clk)
	sh, err := st.Create(share.CreateInput{
		DocID:     "doc-000001",
		DocKey:    "documents/a.txt",
		Tenant:    "acme",
		CreatedBy: "amara",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !sh.ExpiresAt.Equal(now.Add(share.DefaultTTL)) {
		t.Fatalf("expires = %v, want %v", sh.ExpiresAt, now.Add(share.DefaultTTL))
	}
	if _, err := st.Create(share.CreateInput{DocID: "doc-1", DocKey: "a.txt", Tenant: "acme", CreatedBy: "amara", TTL: -time.Minute}); !errors.Is(err, share.ErrInvalid) {
		t.Fatalf("negative ttl: err = %v, want ErrInvalid", err)
	}
	if _, err := st.Create(share.CreateInput{DocID: "doc-1", DocKey: "a.txt", Tenant: "acme", CreatedBy: "amara", MaxUses: share.MaxUsesLimit + 1}); !errors.Is(err, share.ErrInvalid) {
		t.Fatalf("max_uses above limit: err = %v, want ErrInvalid", err)
	}
}

func TestExpiryAndRevocation(t *testing.T) {
	clk, now := newClock()
	st := share.NewStore(clk)
	sh, err := st.Create(share.CreateInput{
		DocID:     "doc-000001",
		DocKey:    "documents/a.txt",
		Tenant:    "acme",
		CreatedBy: "amara",
		TTL:       time.Hour,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	*now = now.Add(time.Hour)
	if _, err := st.Redeem(sh.Token, share.AccessView); !errors.Is(err, share.ErrExpired) {
		t.Fatalf("expired redeem: err = %v, want ErrExpired", err)
	}

	sh2, err := st.Create(share.CreateInput{
		DocID:     "doc-000002",
		DocKey:    "documents/b.txt",
		Tenant:    "acme",
		CreatedBy: "amara",
		TTL:       time.Hour,
	})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	if _, err := st.Revoke(sh2.ID, "globex"); !errors.Is(err, share.ErrNotFound) {
		t.Fatalf("cross-tenant revoke: err = %v, want ErrNotFound", err)
	}
	if n := st.RevokeByDoc("doc-000002", "acme"); n != 1 {
		t.Fatalf("revoke by doc = %d, want 1", n)
	}
	if _, err := st.Redeem(sh2.Token, share.AccessView); !errors.Is(err, share.ErrRevoked) {
		t.Fatalf("revoked redeem: err = %v, want ErrRevoked", err)
	}
}

func TestDownloadDeniedOnViewOnlyLink(t *testing.T) {
	clk, _ := newClock()
	st := share.NewStore(clk)
	sh, err := st.Create(share.CreateInput{
		DocID:         "doc-000001",
		DocKey:        "documents/viewonly.txt",
		Tenant:        "acme",
		CreatedBy:     "amara",
		AllowDownload: false,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := st.Redeem(sh.Token, share.AccessDownload); !errors.Is(err, share.ErrDownloadDenied) {
		t.Fatalf("download on view-only: err = %v, want ErrDownloadDenied", err)
	}
}

func TestListFiltersByTenantAndDoc(t *testing.T) {
	clk, _ := newClock()
	st := share.NewStore(clk)
	if _, err := st.Create(share.CreateInput{DocID: "doc-1", DocKey: "documents/1.txt", Tenant: "acme", CreatedBy: "amara"}); err != nil {
		t.Fatalf("create 1: %v", err)
	}
	if _, err := st.Create(share.CreateInput{DocID: "doc-2", DocKey: "documents/2.txt", Tenant: "acme", CreatedBy: "amara"}); err != nil {
		t.Fatalf("create 2: %v", err)
	}
	if _, err := st.Create(share.CreateInput{DocID: "doc-1", DocKey: "documents/1.txt", Tenant: "globex", CreatedBy: "bob"}); err != nil {
		t.Fatalf("create 3: %v", err)
	}
	if got := st.List("acme", "", 10); len(got) != 2 {
		t.Fatalf("acme list = %d, want 2", len(got))
	}
	if got := st.List("acme", "doc-1", 10); len(got) != 1 {
		t.Fatalf("acme doc-1 list = %d, want 1", len(got))
	}
}
