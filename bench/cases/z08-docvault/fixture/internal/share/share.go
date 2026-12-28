// Package share manages expiring, revocable read-only share links for stored documents.
package share

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Errors returned by the share package. Callers map them to HTTP status codes with errors.Is.
var (
	ErrNotFound       = errors.New("share: link not found")
	ErrExpired        = errors.New("share: link expired")
	ErrRevoked        = errors.New("share: link revoked")
	ErrExhausted      = errors.New("share: link reached its use limit")
	ErrInvalid        = errors.New("share: invalid link request")
	ErrDownloadDenied = errors.New("share: link does not allow downloads")
	ErrLimit          = errors.New("share: tenant share limit reached")
)

const (
	DefaultTTL         = 24 * time.Hour
	MaxTTL             = 30 * 24 * time.Hour
	MaxLabel           = 120
	MaxUsesLimit       = 1000
	MaxSharesPerTenant = 500
)

// AccessMode identifies which operation a caller is attempting with a share token.
type AccessMode int

const (
	AccessView AccessMode = iota
	AccessDownload
)

// String returns a short label for logs and audit details.
func (m AccessMode) String() string {
	if m == AccessDownload {
		return "download"
	}
	return "view"
}

// Share is the metadata of one share link. Token is populated only in the return value of Create;
// lookups and listings leave it empty because the store keeps only its digest.
type Share struct {
	ID            string    `json:"id"`
	Token         string    `json:"token,omitempty"`
	DocID         string    `json:"doc_id"`
	DocKey        string    `json:"doc_key"`
	Tenant        string    `json:"tenant"`
	CreatedBy     string    `json:"created_by"`
	Label         string    `json:"label,omitempty"`
	AllowDownload bool      `json:"allow_download"`
	MaxUses       int       `json:"max_uses"`
	Uses          int       `json:"uses"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	Revoked       bool      `json:"revoked"`
	RevokedAt     time.Time `json:"revoked_at,omitempty"`
}

// CreateInput holds the fields required to mint a share link. A zero TTL defaults to DefaultTTL,
// and a zero MaxUses means unlimited uses until expiry or revocation.
type CreateInput struct {
	DocID, DocKey, Tenant, CreatedBy, Label string
	TTL                                     time.Duration
	MaxUses                                 int
	AllowDownload                           bool
}

// Normalize validates and fills defaults on a CreateInput before storage.
func (in CreateInput) Normalize() (CreateInput, error) {
	in.DocID, in.DocKey = strings.TrimSpace(in.DocID), strings.TrimSpace(in.DocKey)
	in.Tenant, in.CreatedBy = strings.TrimSpace(in.Tenant), strings.TrimSpace(in.CreatedBy)
	in.Label = strings.TrimSpace(in.Label)
	if in.DocID == "" || in.DocKey == "" || in.Tenant == "" || in.CreatedBy == "" {
		return CreateInput{}, fmt.Errorf("%w: missing required field", ErrInvalid)
	}
	if len(in.Label) > MaxLabel {
		return CreateInput{}, fmt.Errorf("%w: label longer than %d bytes", ErrInvalid, MaxLabel)
	}
	if in.TTL == 0 {
		in.TTL = DefaultTTL
	}
	if in.TTL < 0 || in.TTL > MaxTTL {
		return CreateInput{}, fmt.Errorf("%w: ttl must be between 1s and %s", ErrInvalid, MaxTTL)
	}
	if in.MaxUses < 0 || in.MaxUses > MaxUsesLimit {
		return CreateInput{}, fmt.Errorf("%w: max_uses must be between 0 and %d", ErrInvalid, MaxUsesLimit)
	}
	return in, nil
}

// IsActive reports whether the share link can still be redeemed at now.
func (s Share) IsActive(now time.Time) bool {
	return !s.Revoked && now.Before(s.ExpiresAt) && (s.MaxUses == 0 || s.Uses < s.MaxUses)
}

// RemainingUses reports how many uses remain, or -1 for an unlimited link.
func (s Share) RemainingUses() int {
	if s.MaxUses == 0 {
		return -1
	}
	if rem := s.MaxUses - s.Uses; rem > 0 {
		return rem
	}
	return 0
}

// PublicURL returns the relative HTTP path that opens a share token.
func PublicURL(token string) string { return "/s/" + token }
