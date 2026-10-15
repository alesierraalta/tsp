package bench

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/alesierraalta/tsp/internal/assets"
)

// benchSkill is the skill text a bench arm carries in its prompt. The prompt replaces the file read:
// the run gets the skill's bytes before it starts instead of spending a turn discovering and loading
// SKILL.md, which is the same content either way. Every other config mode gets no text here, because
// only the bench arm measures this delivery.
func benchSkill(opts Options) (string, bool) {
	if opts.ConfigMode != ConfigBench {
		return "", false
	}
	b, err := fs.ReadFile(assets.Skills(), "test-strategy/SKILL.md")
	if err != nil {
		return "", false
	}
	return string(b), true
}

// recordNote is appended after the run's instruction and overrides the skill's closing line for a
// bench run: the record's content and format are the skill's, but the reply carries it and the
// harness stores it, so the run spends neither the plan write nor the round trip that follows it.
const recordNote = `Harness note (it overrides the skill's last line): the skill text above is already in this prompt, so do not read SKILL.md. Do not write docs/testing/test-plan.md either. End your final reply with the two markdown tables themselves — Findings first, then Evidence ledger, exactly the template's columns, not a short list and not wrapped in code fences. The harness stores them at docs/testing/test-plan.md.`

// recordTables pulls the two record tables out of a run's final reply. A table starts at a `|` line
// whose header names it — Findings carries a Location column, the Evidence ledger a Command column —
// and a blank line, a code fence, or prose closes it; fences around a table are stripped because the
// plan reader documents a fenced table instead of scoring it. The tables the reply ends with win
// over an example quoted earlier, since the record note asks for them at the end. An error means the
// reply carries no record: the caller then leaves the workspace exactly as it is.
func recordTables(reply string) (findings, ledger string, err error) {
	var buf []string
	kind := byte(0) // 'f' for Findings, 'l' for the Evidence ledger, 0 for a table no reader wants
	started := false
	flush := func() {
		if started && kind != 0 {
			table := strings.Join(buf, "\n")
			if kind == 'f' {
				findings = table
			} else {
				ledger = table
			}
		}
		buf, kind, started = nil, 0, false
	}
	kindOf := func(header string) byte {
		h := strings.ToLower(header)
		switch {
		case strings.Contains(h, "location"):
			return 'f'
		case strings.Contains(h, "command"):
			return 'l'
		}
		return 0
	}
	for _, line := range strings.Split(reply, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			continue
		}
		if strings.HasPrefix(t, "|") {
			if !started {
				started, kind = true, kindOf(t)
				if kind == 0 {
					continue // a pipe line that names no table: drop it and everything until the block ends
				}
			} else if k := kindOf(t); k != 0 && k != kind {
				flush() // the next table begins without a blank line between them
				started, kind = true, k
			}
			buf = append(buf, t)
			continue
		}
		if t == "" && started {
			flush() // the blank line is where one markdown table ends and the next begins
			continue
		}
		if t == "" {
			continue
		}
		flush()
	}
	flush()
	if findings == "" || ledger == "" {
		return "", "", fmt.Errorf("the final reply carries no record table (findings=%q ledger=%q)", findings, ledger)
	}
	return findings, ledger, nil
}

// storeRecord writes the reply's two tables as the plan the scorer reads. Only a reply that carries
// both tables writes anything: every other reply returns an error and leaves whatever the agent put
// at PlanPath — its own file when it wrote one anyway, nothing when it did not — so a fallback run
// behaves exactly as the unmodified runner does.
func storeRecord(ws, reply string) error {
	findings, ledger, err := recordTables(reply)
	if err != nil {
		return err
	}
	doc := "## Findings\n\n" + findings + "\n\n## Evidence ledger\n\n" + ledger + "\n"
	path := filepath.Join(ws, PlanPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(doc), 0o644)
}
