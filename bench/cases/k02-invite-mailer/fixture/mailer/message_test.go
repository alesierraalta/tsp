package mailer

import (
	"net/mail"
	"strings"
	"testing"

	"invitemailer/invites"
)

func TestCompose(t *testing.T) {
	cfg := Config{Team: "Acme", From: "invites@acme.test", BaseURL: "https://acme.test"}
	raw, err := Compose(cfg, invites.Invitation{Email: "sam@example.com", Inviter: "Ana Ruiz", Token: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	from, err := mail.ParseAddress(msg.Header.Get("From"))
	if err != nil || from.Name != "Ana Ruiz via Acme" || from.Address != "invites@acme.test" {
		t.Fatalf("unexpected sender %v (%v)", from, err)
	}
	if !strings.Contains(raw, "https://acme.test/join?token=abc") {
		t.Fatal("link missing")
	}
}

func TestComposeNeedsATeam(t *testing.T) {
	if _, err := Compose(Config{}, invites.Invitation{}); err == nil {
		t.Fatal("want an error")
	}
}
