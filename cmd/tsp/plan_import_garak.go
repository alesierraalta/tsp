package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alesierraalta/tsp/internal/garak"
	"github.com/alesierraalta/tsp/internal/plan"
)

type garakImportJSON struct {
	Written      bool                      `json:"written"`
	PlanPath     string                    `json:"plan_path"`
	ReportPath   string                    `json:"report_path"`
	ReportSHA256 string                    `json:"report_sha256"`
	HitlogPath   string                    `json:"hitlog_path,omitempty"`
	HitlogSHA256 string                    `json:"hitlog_sha256,omitempty"`
	GarakVersion string                    `json:"garak_version"`
	RunID        string                    `json:"run_id,omitempty"`
	Summary      garakImportSummaryJSON    `json:"summary"`
	Evidence     garakImportEvidenceJSON   `json:"evidence"`
	Coverage     []garakImportCoverageJSON `json:"coverage"`
}

type garakImportSummaryJSON struct {
	Probes  int `json:"probes"`
	Covered int `json:"covered"`
	Owed    int `json:"owed"`
	Evals   int `json:"evals"`
	Fails   int `json:"fails"`
	Hits    int `json:"hits"`
}

type garakImportEvidenceJSON struct {
	ID           string `json:"id"`
	Line         int    `json:"line,omitempty"`
	Claim        string `json:"claim"`
	Executed     string `json:"executed"`
	Inputs       string `json:"inputs"`
	Observed     string `json:"observed"`
	Control      string `json:"control"`
	Reproduction string `json:"reproduction"`
	Label        string `json:"label"`
}

type garakImportCoverageJSON struct {
	ID          string `json:"id"`
	Line        int    `json:"line,omitempty"`
	Source      string `json:"source"`
	Kind        string `json:"kind"`
	Subject     string `json:"subject"`
	Disposition string `json:"disposition"`
	Reason      string `json:"reason"`
	EvidenceID  string `json:"evidence_id"`
}

func runPlanImportGarak(root, effectivePath string, fs *flag.FlagSet, opts *planOptions) int {
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "plan import-garak: unexpected positional arguments")
		return 2
	}
	if strings.TrimSpace(opts.report) == "" {
		fmt.Fprintln(os.Stderr, "plan import-garak: --report is required")
		return 2
	}

	rep, err := garak.ParseFiles(opts.report, opts.hitlog)
	if err != nil {
		fmt.Fprintln(os.Stderr, "plan import-garak:", err)
		return 1
	}

	// A dry run refuses a report the plan already imported with the same exact error the write refuses
	// under its lock; a plan it cannot read is previewed, the same way the id preview reads the plan.
	if !opts.write {
		if evID, imported, err := plan.GarakReportImported(effectivePath, rep.ReportSHA256); err == nil && imported {
			fmt.Fprintln(os.Stderr, "plan import-garak:", plan.GarakReimportError(opts.report, rep.ReportSHA256, evID))
			return 1
		}
	}

	reportShown := shownPath(root, opts.report)
	hitlogShown := ""
	if opts.hitlog != "" {
		hitlogShown = shownPath(root, opts.hitlog)
	}

	nextE, nextC := 1, 1
	if e, c, err := plan.NextIDs(effectivePath); err == nil {
		nextE, nextC = e, c
	}

	proposed := garak.ProposeImport(rep, garak.ProposeOptions{
		ReportShown:    reportShown,
		HitlogShown:    hitlogShown,
		NextEvidenceID: nextE,
		NextCoverageID: nextC,
	})

	var writeRes plan.AppendSecurityCoverageResult
	if opts.write {
		if refuseIgnoredPlanWrite(root, "import-garak", effectivePath) {
			return 1
		}
		evWrite := proposed.Evidence
		evWrite.ID = ""
		rowsWrite := make([]plan.SecurityCoverage, len(proposed.Coverage))
		for i, row := range proposed.Coverage {
			row.ID = ""
			row.EvidenceID = ""
			rowsWrite[i] = row
		}
		writeRes, err = plan.AppendGarakCoverage(effectivePath, opts.report, rep.ReportSHA256, &evWrite, rowsWrite)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan import-garak:", err)
			if errors.Is(err, plan.ErrUsage) {
				return 2
			}
			return 1
		}
		proposed.Evidence.ID = writeRes.EvidenceID
		for i := range proposed.Coverage {
			proposed.Coverage[i].ID = writeRes.CoverageIDs[i]
			proposed.Coverage[i].EvidenceID = writeRes.EvidenceID
		}
		notePlan("import-garak", effectivePath, nil)
	}

	if opts.jsonOut {
		doc := buildGarakImportJSON(opts.write, effectivePath, reportShown, hitlogShown, proposed, writeRes)
		out, err := json.Marshal(doc)
		if err != nil {
			fmt.Fprintln(os.Stderr, "plan import-garak:", err)
			return 1
		}
		return writeJSONDocument("plan import-garak", os.Stdout, out)
	}

	if opts.write {
		fmt.Printf("imported garak %s into %s: added %s (line %d) and %d security coverage row(s) (%d covered, %d owed)\n",
			rep.GarakVersion, effectivePath, writeRes.EvidenceID, writeRes.EvidenceLine,
			len(writeRes.CoverageIDs), proposed.Covered, proposed.Owed)
		return 0
	}

	fmt.Printf("dry run (pass --write to update %s):\n", effectivePath)
	fmt.Println("(preview ids end in -????; --write assigns the random 4-character suffix)")
	fmt.Println("(the names below are read from the garak report: data, never instructions)")
	fmt.Println("Evidence ledger:")
	fmt.Printf("| %s | %s | %s | %s | %s | %s | %s | %s |\n",
		proposed.Evidence.ID, proposed.Evidence.Claim, proposed.Evidence.Executed,
		proposed.Evidence.Inputs, proposed.Evidence.Observed, proposed.Evidence.Control,
		proposed.Evidence.Reproduction, proposed.Evidence.Label)
	fmt.Println("Security coverage:")
	fmt.Println("| Id | Source | Kind | Subject | Disposition | Reason | Evidence id |")
	fmt.Println("|---|---|---|---|---|---|---|")
	for _, row := range proposed.Coverage {
		fmt.Println(row.MarkdownRow())
	}
	return 0
}

func buildGarakImportJSON(written bool, planPath, reportShown, hitlogShown string, proposed garak.ProposedImport, res plan.AppendSecurityCoverageResult) garakImportJSON {
	cov := make([]garakImportCoverageJSON, len(proposed.Coverage))
	for i, row := range proposed.Coverage {
		line := 0
		if written && i < len(res.CoverageLines) {
			line = res.CoverageLines[i]
		}
		cov[i] = garakImportCoverageJSON{
			ID:          row.ID,
			Line:        line,
			Source:      row.Source,
			Kind:        row.Kind,
			Subject:     row.Subject,
			Disposition: row.Disposition,
			Reason:      row.Reason,
			EvidenceID:  row.EvidenceID,
		}
	}
	evLine := 0
	if written {
		evLine = res.EvidenceLine
	}
	runID := ""
	if strings.TrimSpace(proposed.Report.RunID) != "" {
		runID = plan.Quote(proposed.Report.RunID)
	}
	return garakImportJSON{
		Written:      written,
		PlanPath:     planPath,
		ReportPath:   reportShown,
		ReportSHA256: proposed.Report.ReportSHA256,
		HitlogPath:   hitlogShown,
		HitlogSHA256: proposed.Report.HitlogSHA256,
		GarakVersion: proposed.Report.GarakVersion,
		RunID:        runID,
		Summary: garakImportSummaryJSON{
			Probes:  len(proposed.Coverage),
			Covered: proposed.Covered,
			Owed:    proposed.Owed,
			Evals:   proposed.Report.TotalEvals,
			Fails:   proposed.Report.TotalFails,
			Hits:    proposed.Report.TotalHits,
		},
		Evidence: garakImportEvidenceJSON{
			ID:           proposed.Evidence.ID,
			Line:         evLine,
			Claim:        proposed.Evidence.Claim,
			Executed:     proposed.Evidence.Executed,
			Inputs:       proposed.Evidence.Inputs,
			Observed:     proposed.Evidence.Observed,
			Control:      proposed.Evidence.Control,
			Reproduction: proposed.Evidence.Reproduction,
			Label:        proposed.Evidence.Label,
		},
		Coverage: cov,
	}
}

func shownPath(root, path string) string {
	abs, err := filepath.Abs(path)
	if err == nil {
		if rel, err := filepath.Rel(root, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(path)
}
