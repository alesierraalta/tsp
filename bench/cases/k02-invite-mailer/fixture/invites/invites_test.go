package invites

import (
	"testing"
	"time"
)

func TestInviteAndAccept(t *testing.T) {
	book := NewBook(time.Now)
	inv, err := book.Invite("Sam@example.com", "Ana")
	if err != nil {
		t.Fatal(err)
	}
	again, err := book.Invite("sam@example.com", "Ana")
	if err != nil || again.Token != inv.Token {
		t.Fatalf("want the same link, got %q and %q (%v)", inv.Token, again.Token, err)
	}
	if !book.Accept(inv.Token) || book.Accept(inv.Token) {
		t.Fatal("a link works exactly once")
	}
}

func TestExpiry(t *testing.T) {
	clock := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	book := NewBook(func() time.Time { return clock })
	inv, err := book.Invite("sam@example.com", "Ana")
	if err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(Lifetime + time.Hour)
	if book.Accept(inv.Token) {
		t.Fatal("expired link accepted")
	}
}

func TestInvalidAddress(t *testing.T) {
	if _, err := NewBook(time.Now).Invite("not-an-address", "Ana"); err == nil {
		t.Fatal("want an error")
	}
}
