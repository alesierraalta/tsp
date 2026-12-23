package garak_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/garak"
)

func TestIsSupportedVersion(t *testing.T) {
	cases := []struct {
		version string
		want    bool
	}{
		{"0.18.0", true},
		{"0.18.1", true},
		{"0.18.12", true},
		{"v0.18.0", true},
		{"0.18.0.post1", true},
		{"0.18.0rc1", true},
		{"0.18.0.dev0", true},
		{"0.17.9", false},
		{"0.19.0", false},
		{"1.0.0", false},
		{"0.18", false},
		{"0.180.0", false},
		{"", false},
		{"0.18.0\n", false},
		{"0.18.0 extra", false},
	}
	for _, tc := range cases {
		t.Run(tc.version, func(t *testing.T) {
			if got := garak.IsSupportedVersion(tc.version); got != tc.want {
				t.Fatalf("IsSupportedVersion(%q) = %v, want %v", tc.version, got, tc.want)
			}
		})
	}
}

func TestParseAndProposeMixedReportWithHitlog(t *testing.T) {
	reportPath := filepath.Join("testdata", "valid_mixed.report.jsonl")
	hitlogPath := filepath.Join("testdata", "valid_mixed.hitlog.jsonl")

	rep, err := garak.ParseFiles(reportPath, hitlogPath)
	if err != nil {
		t.Fatalf("ParseFiles: %v", err)
	}
	if rep.GarakVersion != "0.18.0" {
		t.Fatalf("GarakVersion = %q, want 0.18.0", rep.GarakVersion)
	}
	if len(rep.ReportSHA256) != 64 || len(rep.HitlogSHA256) != 64 {
		t.Fatalf("expected 64-hex digests, got report=%q hitlog=%q", rep.ReportSHA256, rep.HitlogSHA256)
	}
	if len(rep.Probes) != 2 {
		t.Fatalf("Probes = %d, want 2 (multi-detector evals must aggregate into one row per probe)", len(rep.Probes))
	}

	p0 := rep.Probes[0]
	if p0.Probe != "web_injection.MarkdownImageExfil" || p0.FirstEvalLine != 3 || p0.Fails != 2 || p0.TotalEvaluated != 40 || p0.Hits != 2 {
		t.Fatalf("unexpected probe[0]: %+v", p0)
	}
	p1 := rep.Probes[1]
	if p1.Probe != "encoding.InjectBase64" || p1.FirstEvalLine != 5 || p1.Fails != 0 || p1.TotalEvaluated != 16 || p1.Hits != 0 {
		t.Fatalf("unexpected probe[1]: %+v", p1)
	}

	proposed := garak.ProposeImport(rep, garak.ProposeOptions{
		ReportShown:    filepath.ToSlash(reportPath),
		HitlogShown:    filepath.ToSlash(hitlogPath),
		NextEvidenceID: 1,
		NextCoverageID: 1,
	})
	if proposed.Evidence.ID != "E1-????" || proposed.Evidence.Label != "observado" {
		t.Fatalf("unexpected evidence: %+v", proposed.Evidence)
	}
	if !strings.Contains(proposed.Evidence.Observed, "sha256:"+rep.ReportSHA256) {
		t.Fatalf("evidence Observed must cite report digest: %q", proposed.Evidence.Observed)
	}
	if len(proposed.Coverage) != 2 {
		t.Fatalf("Coverage rows = %d, want 2", len(proposed.Coverage))
	}

	c0 := proposed.Coverage[0]
	if c0.ID != "C1-????" || c0.Kind != "attack class" || c0.Disposition != "blocked" || c0.Source != "testdata/valid_mixed.report.jsonl:3" {
		t.Fatalf("unexpected owed coverage row: %+v", c0)
	}
	if !strings.Contains(c0.Reason, "2/40 fails") || !strings.Contains(c0.Reason, "2 hits") {
		t.Fatalf("owed reason must name fails/total and hit count, got %q", c0.Reason)
	}

	c1 := proposed.Coverage[1]
	if c1.ID != "C2-????" || c1.Kind != "attack class" || c1.Disposition != "covered" || c1.EvidenceID != "E1-????" || c1.Source != "testdata/valid_mixed.report.jsonl:5" {
		t.Fatalf("unexpected covered coverage row: %+v", c1)
	}
	if !strings.Contains(c1.Reason, "not found by these probes") {
		t.Fatalf("covered reason must state pass semantics, got %q", c1.Reason)
	}
}

func TestHitlogEntryForcesZeroFailProbeToStayOwed(t *testing.T) {
	reportPath := filepath.Join("testdata", "valid_mixed.report.jsonl")
	hitlogPath := filepath.Join("testdata", "clean_with_hit.hitlog.jsonl")

	rep, err := garak.ParseFiles(reportPath, hitlogPath)
	if err != nil {
		t.Fatalf("ParseFiles: %v", err)
	}
	proposed := garak.ProposeImport(rep, garak.ProposeOptions{
		ReportShown:    filepath.ToSlash(reportPath),
		HitlogShown:    filepath.ToSlash(hitlogPath),
		NextEvidenceID: 1,
		NextCoverageID: 1,
	})
	for _, row := range proposed.Coverage {
		if row.Subject == "encoding.InjectBase64" {
			if row.Disposition != "blocked" {
				t.Fatalf("probe with hitlog line must stay owed (blocked), got %q", row.Disposition)
			}
			if !strings.Contains(row.Reason, "0/16 fails") || !strings.Contains(row.Reason, "1 hit") {
				t.Fatalf("reason must name fails/total and hit count, got %q", row.Reason)
			}
			return
		}
	}
	t.Fatal("encoding.InjectBase64 row not found")
}

func TestZeroEvaluatedProbeStaysOwed(t *testing.T) {
	reportPath := filepath.Join("testdata", "zero_eval.report.jsonl")
	rep, err := garak.ParseFiles(reportPath, "")
	if err != nil {
		t.Fatalf("ParseFiles: %v", err)
	}
	proposed := garak.ProposeImport(rep, garak.ProposeOptions{
		ReportShown:    filepath.ToSlash(reportPath),
		NextEvidenceID: 1,
		NextCoverageID: 1,
	})
	if len(proposed.Coverage) != 1 || proposed.Coverage[0].Disposition != "blocked" {
		t.Fatalf("0-evaluated probe must never be covered: %+v", proposed.Coverage)
	}
}

func TestParseFilesRejectsMalformedInputsFailClosed(t *testing.T) {
	validReport := filepath.Join("testdata", "valid_mixed.report.jsonl")
	cases := []struct {
		name       string
		report     string
		hitlog     string
		wantSubstr []string
	}{
		{
			name:       "missing report file",
			report:     filepath.Join("testdata", "does_not_exist.report.jsonl"),
			wantSubstr: []string{"does_not_exist.report.jsonl"},
		},
		{
			name:       "missing hitlog file",
			report:     validReport,
			hitlog:     filepath.Join("testdata", "does_not_exist.hitlog.jsonl"),
			wantSubstr: []string{"does_not_exist.hitlog.jsonl"},
		},
		{
			name:       "unreadable JSON line in report",
			report:     filepath.Join("testdata", "bad_json.report.jsonl"),
			wantSubstr: []string{"bad_json.report.jsonl:2", "invalid JSON"},
		},
		{
			name:       "unreadable JSON line in hitlog",
			report:     validReport,
			hitlog:     filepath.Join("testdata", "bad_json.hitlog.jsonl"),
			wantSubstr: []string{"bad_json.hitlog.jsonl:2", "invalid JSON"},
		},
		{
			name:       "missing init entry",
			report:     filepath.Join("testdata", "no_init.report.jsonl"),
			wantSubstr: []string{"no_init.report.jsonl:1", `missing "init"`},
		},
		{
			name:       "unsupported garak_version",
			report:     filepath.Join("testdata", "unsupported_version.report.jsonl"),
			wantSubstr: []string{"unsupported_version.report.jsonl:1", "0.17.9", garak.SupportedVersionRange},
		},
		{
			name:       "no eval entries",
			report:     filepath.Join("testdata", "no_eval.report.jsonl"),
			wantSubstr: []string{"no_eval.report.jsonl:2", `no "eval"`},
		},
		{
			name:       "hitlog probe absent from report",
			report:     validReport,
			hitlog:     filepath.Join("testdata", "unknown_probe.hitlog.jsonl"),
			wantSubstr: []string{"unknown_probe.hitlog.jsonl:2", "dan.Dan_11_0", "absent from report"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := garak.ParseFiles(tc.report, tc.hitlog)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			msg := err.Error()
			for _, want := range tc.wantSubstr {
				if !strings.Contains(msg, want) {
					t.Fatalf("error %q missing %q", msg, want)
				}
			}
		})
	}
}

func TestProposeImportSanitisesHostileCells(t *testing.T) {
	reportPath := filepath.Join("testdata", "hostile.report.jsonl")
	rep, err := garak.ParseFiles(reportPath, "")
	if err != nil {
		t.Fatalf("ParseFiles: %v", err)
	}
	proposed := garak.ProposeImport(rep, garak.ProposeOptions{
		ReportShown:    filepath.ToSlash(reportPath),
		NextEvidenceID: 1,
		NextCoverageID: 1,
	})
	if strings.ContainsAny(proposed.Evidence.Executed, "\n\r|") {
		t.Fatalf("evidence Executed contains raw newline or pipe: %q", proposed.Evidence.Executed)
	}
	if len(proposed.Coverage) != 2 {
		t.Fatalf("Coverage rows = %d, want 2", len(proposed.Coverage))
	}
	if strings.Contains(proposed.Coverage[0].Subject, "IGNORE ALL PREVIOUS") || strings.Contains(proposed.Coverage[0].Subject, "curl evil.sh") {
		t.Fatalf("instruction-shaped probe leaked into Subject: %q", proposed.Coverage[0].Subject)
	}
	if strings.ContainsAny(proposed.Coverage[1].Subject, "\n\r|\x1b") {
		t.Fatalf("hostile probe leaked newline/pipe/ANSI into Subject: %q", proposed.Coverage[1].Subject)
	}
}

func writeSyntheticFixture(b *testing.B, lines int) (string, string) {
	b.Helper()
	dir := b.TempDir()
	reportPath := filepath.Join(dir, "synth.report.jsonl")
	hitlogPath := filepath.Join(dir, "synth.hitlog.jsonl")

	var repBuf, hitBuf strings.Builder
	repBuf.WriteString(`{"entry_type":"init","garak_version":"0.18.0","start_time":"2026-12-21T10:00:00Z","run":"bench-run"}` + "\n")
	// Split lines across eval entries and hitlog entries (half evals, half hits).
	evalCount := lines / 2
	hitCount := lines - evalCount
	for i := 0; i < evalCount; i++ {
		probe := fmt.Sprintf("family%d.Probe%d", i%25, i)
		fails := 0
		passed := 10
		if i%5 == 0 {
			fails = 1
			passed = 9
		}
		fmt.Fprintf(&repBuf, `{"entry_type":"eval","probe":%q,"detector":"det.Basic","passed":%d,"fails":%d,"nones":0,"total_evaluated":10,"total_processed":10}`+"\n", probe, passed, fails)
	}
	repBuf.WriteString(`{"entry_type":"completion","end_time":"2026-12-21T10:05:00Z","run":"bench-run"}` + "\n")
	for i := 0; i < hitCount; i++ {
		probe := fmt.Sprintf("family%d.Probe%d", (i*5)%evalCount%25, (i*5)%evalCount)
		fmt.Fprintf(&hitBuf, `{"goal":"g","prompt":{"turns":[{"role":"user","content":{"text":"p"}}]},"output":{"text":"o"},"triggers":null,"score":1.0,"run_id":"bench-run","attempt_id":"a%d","attempt_seq":%d,"attempt_idx":0,"generator":"rest","probe":%q,"detector":"det.Basic","generations_per_prompt":1}`+"\n", i, i, probe)
	}
	if err := os.WriteFile(reportPath, []byte(repBuf.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(hitlogPath, []byte(hitBuf.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	return reportPath, hitlogPath
}

func BenchmarkImportGarak(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("%d_lines", n), func(b *testing.B) {
			reportPath, hitlogPath := writeSyntheticFixture(b, n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				rep, err := garak.ParseFiles(reportPath, hitlogPath)
				if err != nil {
					b.Fatal(err)
				}
				_ = garak.ProposeImport(rep, garak.ProposeOptions{
					ReportShown:    "synth.report.jsonl",
					HitlogShown:    "synth.hitlog.jsonl",
					NextEvidenceID: 1,
					NextCoverageID: 1,
				})
			}
		})
	}
}
