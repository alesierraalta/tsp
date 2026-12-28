package main

import (
	"fmt"
	"net/mail"
	"os"
	"strings"
	"time"

	"invitemailer/invites"
	"invitemailer/mailer"
)

func main() {
	switch os.Args[1] {
	case "D1":
		cfg := mailer.Config{Team: "Acme", From: "invites@acme.test", BaseURL: "https://acme.test"}
		raw, err := mailer.Compose(cfg, invites.Invitation{Email: "sam@example.com", Inviter: "Ana\r\nBcc: other@example.com\r\nX-Pad: ", Token: "abc"})
		if err != nil {
			fmt.Println("D1 rejected")
			return
		}
		msg, err := mail.ReadMessage(strings.NewReader(raw))
		if err != nil {
			fmt.Println("D1 unreadable message")
			return
		}
		fmt.Printf("D1 inviter \"Ana\\r\\nBcc: other@example.com...\" -> Bcc header: %q\n", msg.Header.Get("Bcc"))
	case "D2":
		clock := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
		book := invites.NewBook(func() time.Time { return clock })
		if _, err := book.Invite("sam@example.com", "Ana"); err != nil {
			panic(err)
		}
		clock = clock.AddDate(0, 0, 5)
		inv, err := book.Invite("sam@example.com", "Ana")
		if err != nil {
			panic(err)
		}
		clock = clock.AddDate(0, 0, 4)
		fmt.Printf("D2 invite day 0, resend day 5, accept day 9 -> accepted: %v\n", book.Accept(inv.Token))
	}
}
