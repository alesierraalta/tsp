# invitemailer

Creates team invitations and composes the e-mail that carries the link.

```go
book := invites.NewBook(time.Now)
inv, err := book.Invite("new.person@example.com", "Ana Ruiz")
msg, err := mailer.Compose(cfg, inv)
ok := book.Accept(inv.Token)
```

`Compose` returns the whole message (headers, a blank line, the body), ready to hand to an
SMTP client. The sender is shown as "<inviter> via <team>", with the service's own address.

## Invitations

- Addresses are matched without regard to letter case.
- Inviting an address that already has a pending invitation sends the same link again.
- A link can be used once, and expires seven days after the invitation was last sent.
