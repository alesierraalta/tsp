// Package invites keeps the pending invitations of a team.
package invites

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/mail"
	"strings"
	"sync"
	"time"
)

// Lifetime is how long a link stays usable after it was sent.
const Lifetime = 7 * 24 * time.Hour

// Invitation is one pending invitation.
type Invitation struct {
	Email     string
	Inviter   string
	Token     string
	CreatedAt time.Time
	SentAt    time.Time
}

// Book holds the pending invitations. It is safe for concurrent use.
type Book struct {
	mu      sync.Mutex
	now     func() time.Time
	byEmail map[string]*Invitation
}

// NewBook returns an empty book that reads the time from now.
func NewBook(now func() time.Time) *Book {
	return &Book{now: now, byEmail: map[string]*Invitation{}}
}

// Invite creates an invitation, or renews the pending one for the address.
func (b *Book) Invite(email, inviter string) (Invitation, error) {
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email {
		return Invitation{}, errors.New("invalid e-mail address")
	}
	if strings.TrimSpace(inviter) == "" {
		return Invitation{}, errors.New("inviter name is required")
	}
	key := strings.ToLower(email)

	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	inv, pending := b.byEmail[key]
	if !pending || b.expired(inv, now) {
		token, err := newToken()
		if err != nil {
			return Invitation{}, err
		}
		inv = &Invitation{Email: email, Token: token, CreatedAt: now}
		b.byEmail[key] = inv
	}
	inv.Inviter = inviter
	inv.SentAt = now
	return *inv, nil
}

// Accept consumes the invitation behind a token and reports whether it was usable.
func (b *Book) Accept(token string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for key, inv := range b.byEmail {
		if inv.Token == token {
			delete(b.byEmail, key)
			return !b.expired(inv, b.now())
		}
	}
	return false
}

func (b *Book) expired(inv *Invitation, now time.Time) bool {
	return now.Sub(inv.CreatedAt) > Lifetime
}

func newToken() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}
