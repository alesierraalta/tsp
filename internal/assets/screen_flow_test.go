package assets

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"
)

// Accepted step kinds and the three shared assert checks come from PR Review's flow-run.mjs
// (/home/ale/.claude/skills/pr-review/assets/flow-run.mjs: STEP_TYPES, ASSERT_CHECKS).
// requestCount and disabledWhilePending are this skill's own screen-flow-run.mjs checks (#588), not
// flow-run.mjs ones: they are additive, so a recipe that uses only the shared three still runs in both.
var (
	flowRunStepTypes = map[string]bool{
		"goto":       true,
		"click":      true,
		"fill":       true,
		"press":      true,
		"waitFor":    true,
		"hover":      true,
		"scroll":     true,
		"wait":       true,
		"screenshot": true,
		"assert":     true,
	}
	flowRunAssertChecks = map[string]bool{
		"textVisible":          true,
		"elementHidden":        true,
		"ariaPressed":          true,
		"requestCount":         true,
		"disabledWhilePending": true,
	}
)

type screenFlowRecipe struct {
	ID    string                   `json:"id"`
	Steps []map[string]interface{} `json:"steps"`
}

func TestScreenFlowExampleRecipeMatchesFlowRunFormat(t *testing.T) {
	raw, err := fs.ReadFile(Skills(), "test-strategy/assets/save-button.json")
	if err != nil {
		t.Fatalf("read example recipe: %v", err)
	}
	var recipe screenFlowRecipe
	if err := json.Unmarshal(raw, &recipe); err != nil {
		t.Fatalf("parse example recipe: %v", err)
	}
	if recipe.ID == "" {
		t.Fatal("example recipe must have a non-empty id")
	}
	if len(recipe.Steps) == 0 {
		t.Fatal("example recipe must have at least one step")
	}
	for i, step := range recipe.Steps {
		kind, _ := step["type"].(string)
		if !flowRunStepTypes[kind] {
			t.Errorf("step %d has unsupported type %q (not in flow-run.mjs STEP_TYPES)", i, kind)
		}
		if kind == "assert" {
			check, _ := step["check"].(string)
			if !flowRunAssertChecks[check] {
				t.Errorf("step %d assert has unsupported check %q (not in flow-run.mjs ASSERT_CHECKS)", i, check)
			}
		}
	}

	ref, err := fs.ReadFile(Skills(), "test-strategy/references/screen-flows.md")
	if err != nil {
		t.Fatalf("read screen-flows.md: %v", err)
	}
	refText := strings.ToLower(string(ref))
	for _, limit := range []string{"request count", "disabled while pending"} {
		if !strings.Contains(refText, limit) {
			t.Errorf("references/screen-flows.md must document flow-run.mjs limit %q", limit)
		}
	}
}
