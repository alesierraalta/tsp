package report

import (
	"encoding/csv"
	"strconv"
	"strings"
	"time"

	"example.com/docvault/internal/htmlx"
	"example.com/docvault/internal/share"
	"example.com/docvault/internal/vault"
)

// SharesHeader is the column list of the share-link CSV export.
var SharesHeader = []string{
	"id", "doc_id", "doc_key", "tenant", "created_by", "label",
	"allow_download", "uses", "max_uses", "revoked", "created_at", "expires_at",
}

// SharePageHTML renders the read-only HTML landing page for a redeemed share link. Every value
// carried by the document or share link is escaped through htmlx.
func SharePageHTML(doc vault.Doc, body []byte, sh share.Share, rawToken string, now time.Time) string {
	var b strings.Builder
	b.WriteString("<article class=\"shared-document\">\n<h1>" + htmlx.Escape(doc.Title) + "</h1>\n")
	if sh.Label != "" {
		b.WriteString("<p class=\"share-label\">" + htmlx.Escape(sh.Label) + "</p>\n")
	}
	remaining := "unlimited"
	if rem := sh.RemainingUses(); rem >= 0 {
		remaining = strconv.Itoa(rem)
	}
	b.WriteString("<dl>\n")
	for _, f := range [][2]string{
		{"share", sh.ID}, {"document", doc.ID}, {"kind", doc.Kind},
		{"updated", doc.Updated.UTC().Format(time.RFC3339)},
		{"expires", sh.ExpiresAt.UTC().Format(time.RFC3339)},
		{"remaining_uses", remaining}, {"rendered", now.UTC().Format(time.RFC3339)},
	} {
		b.WriteString("<dt>" + htmlx.Escape(f[0]) + "</dt><dd>" + htmlx.Escape(f[1]) + "</dd>\n")
	}
	b.WriteString("</dl>\n")
	if sh.AllowDownload {
		b.WriteString("<p class=\"download\">" + htmlx.Link(share.PublicURL(rawToken)+"/download", "Download") + "</p>\n")
	}
	b.WriteString("<h2>Body</h2>\n<pre>" + htmlx.Escape(string(body)) + "</pre>\n</article>\n")
	return htmlx.Page(doc.Title, b.String())
}

// SharesCSV renders share links as CSV, passing every text cell through Cell so spreadsheet
// formulas are neutralized before export.
func SharesCSV(shares []share.Share) (string, error) {
	var b strings.Builder
	w := csv.NewWriter(&b)
	if err := w.Write(SharesHeader); err != nil {
		return "", err
	}
	for _, sh := range shares {
		row := []string{
			Cell(sh.ID), Cell(sh.DocID), Cell(sh.DocKey), Cell(sh.Tenant), Cell(sh.CreatedBy), Cell(sh.Label),
			strconv.FormatBool(sh.AllowDownload), strconv.Itoa(sh.Uses), strconv.Itoa(sh.MaxUses),
			strconv.FormatBool(sh.Revoked), sh.CreatedAt.UTC().Format(time.RFC3339), sh.ExpiresAt.UTC().Format(time.RFC3339),
		}
		if err := w.Write(row); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return b.String(), nil
}
