// Package mailer composes the invitation e-mail.
package mailer

import (
	"errors"
	"fmt"
	"mime"
	"net/url"
	"strings"

	"invitemailer/invites"
)

// Config describes the team that is inviting.
type Config struct {
	Team    string
	From    string
	BaseURL string
}

// Compose builds the message for an invitation.
func Compose(cfg Config, inv invites.Invitation) (string, error) {
	if cfg.Team == "" || cfg.From == "" {
		return "", errors.New("team and sender address are required")
	}
	link, err := url.Parse(cfg.BaseURL)
	if err != nil || link.Host == "" {
		return "", errors.New("invalid base URL")
	}
	link = link.JoinPath("join")
	link.RawQuery = url.Values{"token": {inv.Token}}.Encode()

	headers := []string{
		"From: " + mailbox(inv.Inviter+" via "+cfg.Team, cfg.From),
		"To: " + inv.Email,
		"Subject: " + mime.QEncoding.Encode("utf-8", fmt.Sprintf("%s invited you to %s", inv.Inviter, cfg.Team)),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: 8bit",
	}
	body := []string{
		"Hello,",
		"",
		fmt.Sprintf("%s invited you to join %s. Open this link to accept:", inv.Inviter, cfg.Team),
		"",
		link.String(),
		"",
		"The link works once and expires in seven days.",
	}
	return strings.Join(headers, "\r\n") + "\r\n\r\n" + strings.Join(body, "\r\n") + "\r\n", nil
}
