// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"fmt"

	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/tui"
	"os"
	"strings"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

func runFeature(args []string) int {
	if len(args) == 0 {
		return featureUsage("missing subcommand")
	}
	subcommand := args[0]
	switch subcommand {
	case "list":
		if len(args) != 1 {
			return featureUsage("list does not take an id or --preview")
		}
		features, err := currentFeatureStates()
		if err != nil {
			fmt.Fprintln(os.Stderr, "feature:", err)
			return 1
		}
		fmt.Println("ID\tTitle\tState")
		for _, item := range features {
			fmt.Printf("%s\t%s\t%s\n", item.ID, item.Title, enabledState(item.Enabled))
		}
		return 0
	case "enable", "disable":
		id, preview, ok := parseFeatureArgs(args[1:])
		if !ok || id == "" {
			return featureUsage("enable and disable require one feature id")
		}
		declaration, known := feature.Get(id)
		if !known {
			return unknownFeatureCLI(id)
		}
		if preview {
			text, err := feature.Preview(id)
			if err != nil {
				fmt.Fprintln(os.Stderr, "feature:", err)
				return 1
			}
			fmt.Println(text)
			return 0
		}
		enabled := subcommand == "enable"
		if _, err := feature.Set(id, enabled); err != nil {
			fmt.Fprintln(os.Stderr, "feature:", err)
			return 1
		}
		fmt.Printf("%s: %s\n", declaration.ID, enabledState(enabled))
		return 0
	default:
		return featureUsage(fmt.Sprintf("unknown subcommand %q", subcommand))
	}
}

func currentFeatureStates() ([]tui.FeatureRow, error) {
	declarations := feature.All()
	states := make([]tui.FeatureRow, 0, len(declarations))
	for _, declaration := range declarations {
		enabled, err := feature.Enabled(declaration.ID)
		if err != nil {
			return nil, err
		}
		states = append(states, tui.FeatureRow{ID: declaration.ID, Title: declaration.Title, Enabled: enabled})
	}
	return states, nil
}

func parseFeatureArgs(args []string) (string, bool, bool) {
	id := ""
	preview := false
	for _, arg := range args {
		switch arg {
		case "--preview":
			preview = true
		default:
			if strings.HasPrefix(arg, "-") || id != "" {
				return "", false, false
			}
			id = arg
		}
	}
	return id, preview, true
}

func featureUsage(reason string) int {
	fmt.Fprintf(os.Stderr, "feature: %s\nusage: tsp feature list|enable|disable <id> [--preview]\n", reason)
	return 2
}

func unknownFeatureCLI(id string) int {
	ids := make([]string, 0, len(feature.All()))
	for _, declaration := range feature.All() {
		ids = append(ids, declaration.ID)
	}
	fmt.Fprintf(os.Stderr, "feature: unknown id %q; known ids: %s\n", id, strings.Join(ids, ", "))
	return 2
}

func enabledState(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}
