package share

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"
)

type record struct {
	share     Share
	tokenHash [32]byte
}

// Store keeps share links in memory, indexed by identifier and token digest. Every method is safe
// for concurrent use.
type Store struct {
	mu      sync.RWMutex
	byID    map[string]*record
	byToken map[[32]byte]string
	now     func() time.Time
}

// NewStore returns an empty share store stamped by now (or time.Now().UTC when nil).
func NewStore(now func() time.Time) *Store {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Store{byID: make(map[string]*record), byToken: make(map[[32]byte]string), now: now}
}

// SetClock replaces the clock used for creation, expiry and revocation timestamps.
func (s *Store) SetClock(now func() time.Time) {
	if now == nil {
		return
	}
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// Create validates in, mints a random identifier and bearer token, and records the link. The raw
// token is returned only once on the returned Share; later reads omit it.
func (s *Store) Create(in CreateInput) (Share, error) {
	norm, err := in.Normalize()
	if err != nil {
		return Share{}, err
	}
	idBytes, err := randomBytes(8)
	if err != nil {
		return Share{}, fmt.Errorf("share: generate id: %w", err)
	}
	tokBytes, err := randomBytes(32)
	if err != nil {
		return Share{}, fmt.Errorf("share: generate token: %w", err)
	}
	id := "shr-" + hex.EncodeToString(idBytes)
	token := base64.RawURLEncoding.EncodeToString(tokBytes)
	sum := sha256.Sum256([]byte(token))

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if s.activeCountLocked(norm.Tenant, now) >= MaxSharesPerTenant {
		return Share{}, fmt.Errorf("%w: %d active shares for tenant %q", ErrLimit, MaxSharesPerTenant, norm.Tenant)
	}
	sh := Share{
		ID: id, DocID: norm.DocID, DocKey: norm.DocKey, Tenant: norm.Tenant,
		CreatedBy: norm.CreatedBy, Label: norm.Label, AllowDownload: norm.AllowDownload,
		MaxUses: norm.MaxUses, CreatedAt: now, ExpiresAt: now.Add(norm.TTL),
	}
	s.byID[id] = &record{share: sh, tokenHash: sum}
	s.byToken[sum] = id
	sh.Token = token
	return sh, nil
}

// Get returns the metadata of one share link belonging to tenant.
func (s *Store) Get(id, tenant string) (Share, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.byID[id]
	if !ok || rec.share.Tenant != tenant {
		return Share{}, ErrNotFound
	}
	return rec.share, nil
}

// List returns the share links of tenant (and docID when non-empty), newest first. A positive
// limit caps the returned slice.
func (s *Store) List(tenant, docID string, limit int) []Share {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Share, 0)
	for _, rec := range s.byID {
		if rec.share.Tenant == tenant && (docID == "" || rec.share.DocID == docID) {
			out = append(out, rec.share)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Revoke marks a share link of tenant as revoked. Revoking an already revoked link keeps its
// original RevokedAt timestamp and succeeds.
func (s *Store) Revoke(id, tenant string) (Share, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byID[id]
	if !ok || rec.share.Tenant != tenant {
		return Share{}, ErrNotFound
	}
	if !rec.share.Revoked {
		rec.share.Revoked = true
		rec.share.RevokedAt = s.now().UTC()
	}
	return rec.share, nil
}

// RevokeByDoc revokes every active share link targeting docID within tenant and returns how many
// links transitioned to revoked.
func (s *Store) RevokeByDoc(docID, tenant string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	revoked := 0
	for _, rec := range s.byID {
		if rec.share.Tenant == tenant && rec.share.DocID == docID && !rec.share.Revoked {
			rec.share.Revoked = true
			rec.share.RevokedAt = now
			revoked++
		}
	}
	return revoked
}

// Redeem validates rawToken for mode and records one use. A refused request (missing, expired,
// revoked, exhausted, or a download on a view-only link) does not count against a link's max_uses.
func (s *Store) Redeem(rawToken string, mode AccessMode) (Share, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.redeem(rawToken, mode)
	if err != nil {
		return Share{}, err
	}
	return rec.share, nil
}

func (s *Store) redeem(rawToken string, mode AccessMode) (*record, error) {
	if rawToken == "" {
		return nil, fmt.Errorf("%w: empty token", ErrInvalid)
	}
	id, ok := s.byToken[sha256.Sum256([]byte(rawToken))]
	if !ok {
		return nil, ErrNotFound
	}
	rec, ok := s.byID[id]
	if !ok {
		return nil, ErrNotFound
	}
	if rec.share.Revoked {
		return nil, ErrRevoked
	}
	if !s.now().UTC().Before(rec.share.ExpiresAt) {
		return nil, ErrExpired
	}
	if rec.share.MaxUses > 0 && rec.share.Uses >= rec.share.MaxUses {
		return nil, ErrExhausted
	}
	if mode == AccessDownload && !rec.share.AllowDownload {
		return nil, ErrDownloadDenied
	}
	rec.share.Uses++
	return rec, nil
}

// Release returns one previously redeemed use when serving the underlying object fails after
// redemption (for example, a missing object or an unsatisfiable byte range).
func (s *Store) Release(id string) {
	s.mu.Lock()
	if rec, ok := s.byID[id]; ok && rec.share.Uses > 0 {
		rec.share.Uses--
	}
	s.mu.Unlock()
}

func (s *Store) activeCountLocked(tenant string, now time.Time) int {
	n := 0
	for _, rec := range s.byID {
		if rec.share.Tenant == tenant && rec.share.IsActive(now) {
			n++
		}
	}
	return n
}

func randomBytes(n int) ([]byte, error) {
	buf := make([]byte, n)
	_, err := rand.Read(buf)
	return buf, err
}
