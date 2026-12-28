package report_test

import (
	"strings"
	"testing"
	"time"

	"example.com/docvault/internal/report"
	"example.com/docvault/internal/share"
	"example.com/docvault/internal/vault"
)

func TestSharePageEscapesFieldsAndLinksDownload(t *testing.T) {
	doc := vault.Doc{
		ID:      "doc-000001",
		Key:     "documents/report.txt",
		Tenant:  "acme",
		Title:   "Q1 <Summary>",
		Kind:    "article",
		Owner:   "amara",
		Updated: now,
	}
	sh := share.Share{
		ID:            "shr-0123456789abcdef",
		DocID:         doc.ID,
		DocKey:        doc.Key,
		Tenant:        "acme",
		Label:         "<b>review</b>",
		AllowDownload: true,
		MaxUses:       5,
		Uses:          1,
		CreatedAt:     now,
		ExpiresAt:     now.Add(24 * time.Hour),
	}
	page := report.SharePageHTML(doc, []byte("<script>x</script>"), sh, "tok123", now)
	if strings.Contains(page, "<Summary>") || strings.Contains(page, "<b>review</b>") || strings.Contains(page, "<script>") {
		t.Fatalf("share page emitted raw text: %s", page)
	}
	if !strings.Contains(page, `href="/s/tok123/download"`) {
		t.Fatalf("share page omitted download link: %s", page)
	}
	if !strings.Contains(page, "4") {
		t.Fatalf("share page omitted remaining uses: %s", page)
	}
}

func TestSharesCSVDefusesFormulas(t *testing.T) {
	items := []share.Share{
		{
			ID:            "shr-1",
			DocID:         "doc-1",
			DocKey:        "documents/report.txt",
			Tenant:        "acme",
			CreatedBy:     "amara",
			Label:         "=SUM(A1:A2)",
			AllowDownload: false,
			MaxUses:       3,
			Uses:          0,
			CreatedAt:     now,
			ExpiresAt:     now.Add(time.Hour),
		},
	}
	out, err := report.SharesCSV(items)
	if err != nil {
		t.Fatalf("shares csv: %v", err)
	}
	if strings.Contains(out, ",=SUM(A1:A2),") {
		t.Fatalf("shares csv left formula live: %s", out)
	}
	if !strings.Contains(out, "'=SUM(A1:A2)") {
		t.Fatalf("shares csv omitted defused label: %s", out)
	}
}
