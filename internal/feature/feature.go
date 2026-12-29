// Package feature is the registry of optional capabilities: what can be turned on, how it is
// asked, and whether it is on. A slice of declarations, never a plugin system.
package feature

import (
	"fmt"
	"time"

	"github.com/alesierraalta/tsp/internal/state"
)

// Feature is one optional capability the human can toggle.
type Feature struct {
	ID      string // "feedback"
	Title   string // "Feedback"
	Prompt  string // the exact question shown during install/configure
	Help    string // one line under the question
	Preview string // what turning it on does, shown before the toggle moves
	Default bool   // false: opt-in
}

// The ids a caller may name without duplicating a declaration's string.
const (
	HeadlessLoopID = "headless-loop"
	SecondPassID   = "second-pass"
	TelemetryID    = "telemetry"
	PublishGuardID = "publish-guard"
)

var declarations = []Feature{
	{
		ID:      "feedback",
		Title:   "Feedback",
		Prompt:  "¿Quieres activar el feedback para ayudar a mejorar la herramienta?",
		Help:    "Records are anonymized and kept in two local files that are never publishable.",
		Preview: "Feedback records are anonymized in two local files (run-feedback.jsonl and run-feedback.md); both files are never publishable.",
		Default: false,
	},
	{
		// Opt-in and local-only: off writes nothing and creates nothing, so an install that never asks
		// for telemetry carries no directory, no salt and no ledger.
		ID:      TelemetryID,
		Title:   "Telemetry",
		Prompt:  "¿Quieres activar la telemetría de uso local para medir qué hace TSP en cada ejecución?",
		Help:    "Counts, durations and salted pseudonyms in one local file; no code, prompts or paths, and nothing is ever sent anywhere.",
		Preview: "Usage telemetry appends one JSON line per tsp run and one per host run the agent reports to <state root>/telemetry/events.jsonl: subcommand, flag names, exit code, wall time, token counts, model, tool counts and salted repository, machine and session pseudonyms. No code, prompt, finding text, flag value, positional argument or path is ever recorded, and the file stays local.",
		Default: false,
	},
	{
		ID:      "auto-run",
		Title:   "Automatic TSP run",
		Prompt:  "¿Quieres que una sesión donde el repositorio exige TSP lo ejecute sin preguntar?",
		Help:    "On, a required verdict starts the run; off, it asks first. A repository that leaves the decision to you is never affected.",
		Preview: "With the automatic run off, a required verdict asks the same question a repository that leaves the decision to you asks: Sí runs TSP, No declines it for that file.",
		Default: true,
	},
	{
		// Opt-in: the hard23 A/B of the headless loop read flat recall (70/91) at +91% cost, so driving the loop is
		// a session's own choice, never something every headless session pays for.
		ID:      HeadlessLoopID,
		Title:   "Headless TSP loop",
		Prompt:  "¿Quieres que una sesión sin interfaz arregle y vuelva a verificar sola lo que TSP encuentre?",
		Help:    "Driving fix, round and record with no UI costs more model turns: the loop is bounded at twice its round limit.",
		Preview: "On, a session without a UI keeps driving the TSP loop itself: it sends the fix, round and record continuations (and asks the agent to commit), at most twice the loop's round limit per session, so it costs more model turns. Off, a session without a UI stops after the TSP run.",
		Default: false,
	},
	{
		// By default the second pass runs automatically only on large changes (>=300 changed production lines
		// across >=2 production files with unnamed files left): reading 4 caught 50 vs 30 of 72 defects
		// (p < 0.001, cost x1.8), while reading 2 showed small changes gain nothing at +40% cost.
		// Explicit enable runs it on every change; explicit disable turns it off even on large changes.
		ID:      SecondPassID,
		Title:   "Second pass",
		Prompt:  "¿Quieres que el bucle haga una segunda pasada sobre el código sin cambiar antes de pedir arreglos?",
		Help:    "By default, runs automatically only on large changes (at least 300 changed production lines across 2+ files with unnamed files left). Enable to run on every change; disable to turn it off even on large changes.",
		Preview: "Unset (default): turns on automatically after round 1 only for large changes (>=300 changed production lines across >=2 files while unnamed changed files remain). Enabled: runs after round 1 on every change. Disabled: never runs, even on large changes.",
		Default: false,
	},
	{
		// On by default on Unix so agent sessions cannot silently push uncovered code in repositories requiring TSP.
		ID:      PublishGuardID,
		Title:   "Publish guard",
		Prompt:  "¿Quieres bloquear git push cuando el cambio no esté cubierto por TSP?",
		Help:    "Places a session-local git wrapper first on PATH in Pi that checks tsp findings push-guard before push; non-push calls exec real git unchanged. No-op on Windows.",
		Preview: "On (Unix only), the Pi extension writes a small POSIX sh git wrapper under <state root>/git-wrapper and puts it first on the session PATH. Every git push asks tsp findings push-guard and blocks uncovered or unknown commits when TSP is required (or warns once otherwise); every other git call execs the real git unchanged. Off, no wrapper is written and PATH is left untouched. Windows does nothing.",
		Default: true,
	},
}

// All returns every feature in a stable order.
func All() []Feature {
	return append([]Feature(nil), declarations...)
}

// Get answers one feature by id.
func Get(id string) (Feature, bool) {
	for _, feature := range declarations {
		if feature.ID == id {
			return feature, true
		}
	}
	return Feature{}, false
}

// Enabled answers the persisted toggle; a state with no entry answers the feature's Default.
func Enabled(id string) (bool, error) {
	return enabled(id, state.Load)
}

// EnabledReadOnly answers the persisted toggle without resolving the state root by migration. A
// caller that must not move or create anything reads through here.
func EnabledReadOnly(id string) (bool, error) {
	v, _, err := explicit(id, state.LoadReadOnly)
	return v, err
}

// ExplicitReadOnly answers the effective toggle and whether the operator persisted an explicit entry
// in state.json (distinguishing an unset default from an explicit disable).
func ExplicitReadOnly(id string) (bool, bool, error) {
	return explicit(id, state.LoadReadOnly)
}

func enabled(id string, load func() (*state.State, error)) (bool, error) {
	v, _, err := explicit(id, load)
	return v, err
}

func explicit(id string, load func() (*state.State, error)) (bool, bool, error) {
	declaration, ok := Get(id)
	if !ok {
		return false, false, unknownFeature(id)
	}
	current, err := load()
	if err != nil {
		return false, false, err
	}
	if saved, ok := current.Features[id]; ok {
		return saved.Enabled, true, nil
	}
	return declaration.Default, false, nil
}

// Set persists a toggle and reports the timestamp written.
func Set(id string, enabled bool) (string, error) {
	declaration, ok := Get(id)
	if !ok {
		return "", unknownFeature(id)
	}
	current, err := state.Load()
	if err != nil {
		return "", err
	}
	previous, hadPrevious := current.Features[id]
	wasEnabled := declaration.Default
	if hadPrevious {
		wasEnabled = previous.Enabled
	}
	if hadPrevious && wasEnabled == enabled {
		if _, err := current.Save(); err != nil {
			return "", err
		}
		return previous.UpdatedAt, nil
	}

	if current.Features == nil {
		current.Features = make(map[string]state.FeatureState)
	}
	timestamp := time.Now().UTC().Format(time.RFC3339Nano)
	current.Features[id] = state.FeatureState{Enabled: enabled, UpdatedAt: timestamp}
	if _, err := current.Save(); err != nil {
		return "", err
	}
	return timestamp, nil
}

// Preview shows what turning the feature on would do, without turning it on.
func Preview(id string) (string, error) {
	declaration, ok := Get(id)
	if !ok {
		return "", unknownFeature(id)
	}
	return declaration.Preview, nil
}

func unknownFeature(id string) error {
	return fmt.Errorf("unknown feature %q", id)
}
