package mailer

import (
	"mime"
	"strings"
)

var quoting = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// mailbox renders a display name and an address as one header value.
func mailbox(name, address string) string {
	return phrase(name) + " <" + address + ">"
}

func phrase(name string) string {
	for _, r := range name {
		if r > '~' {
			return mime.QEncoding.Encode("utf-8", name)
		}
	}
	return `"` + quoting.Replace(strings.Map(printable, name)) + `"`
}

func printable(r rune) rune {
	if r < ' ' || r == 0x7f {
		return ' '
	}
	return r
}
