package telemetry

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// NewCommand describes one run of one subcommand: its name, the documented sub it ran, the flag
// names it was given, its exit code and its wall time. usage is the CLI's own usage text, so the
// documented subcommands are never duplicated here.
func NewCommand(usage, name string, args []string, exit int, duration time.Duration) Command {
	if duration < 0 {
		duration = 0
	}
	return Command{
		Name:       name,
		Sub:        Subcommand(usage, name, args),
		Flags:      FlagNames(args),
		Exit:       exit,
		DurationMS: duration.Milliseconds(),
	}
}

// flagNameRe is the shape a flag NAME must have to be recorded: a lowercase identifier, never a
// value. A token like "-1" (a negative argument), "-" or "--Definition=x" is dropped with it.
var flagNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// commandHeaderRe matches one entry of the main usage text: two spaces, the command name, a space.
var commandHeaderRe = regexp.MustCompile(`^  ([a-z][a-z0-9-]*)\s`)

// subcommandGroupRe matches one parenthesized list of alternatives inside a usage entry.
var subcommandGroupRe = regexp.MustCompile(`\(([^()]*)\)`)

// FlagNames answers the NAMES of the flags in args, in the order given, deduplicated. A token
// starting with '-' is a flag candidate; the name is what remains after stripping the dashes and
// cutting at '=', and it is kept only when it has the shape of a flag name. Scanning stops at "--",
// after which everything is a positional argument. Values never reach the ledger, because no token
// that is not a flag is read.
func FlagNames(args []string) []string {
	names := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if cut := strings.IndexByte(name, '='); cut >= 0 {
			name = name[:cut]
		}
		if !flagNameRe.MatchString(name) || slices.Contains(names, name) {
			continue
		}
		names = append(names, name)
	}
	return names
}

// Subcommand answers the nested subcommand of one run, and "" when the usage text does not document
// args[0] as one. Only a value the usage's own `(a | b | c)` list names is ever recorded, so a
// positional path or a run slug can never land in the field.
func Subcommand(usage, name string, args []string) string {
	if len(args) == 0 {
		return ""
	}
	candidate := args[0]
	if !flagNameRe.MatchString(candidate) {
		return ""
	}
	if slices.Contains(documentedSubcommands(usage, name), candidate) {
		return candidate
	}
	return ""
}

// documentedSubcommands reads one command's entry in the usage text and answers the non-flag
// alternatives of its parenthesized lists: plan's "(init | check | ...)", findings' lists. Flag
// alternatives such as feedback's "(--template | --file <path>)" name no subcommand and are skipped.
func documentedSubcommands(usage, name string) []string {
	var subcommands []string
	for _, entry := range usageEntries(usage, name) {
		for _, group := range subcommandGroupRe.FindAllStringSubmatch(entry, -1) {
			for alternative := range strings.SplitSeq(group[1], "|") {
				fields := strings.Fields(alternative)
				if len(fields) == 0 {
					continue
				}
				word := fields[0]
				if !flagNameRe.MatchString(word) || slices.Contains(subcommands, word) {
					continue
				}
				subcommands = append(subcommands, word)
			}
		}
	}
	return subcommands
}

// usageEntries answers the lines one command's usage entry occupies: its header line and every
// following indented line, up to a blank line or the next command's header.
func usageEntries(usage, name string) []string {
	var entries []string
	var current *[]string
	flush := func() {
		if current != nil {
			entries = append(entries, strings.Join(*current, "\n"))
			current = nil
		}
	}
	for line := range strings.SplitSeq(usage, "\n") {
		if header := commandHeaderRe.FindStringSubmatch(line); header != nil {
			flush()
			if header[1] == name {
				lines := []string{line}
				current = &lines
			}
			continue
		}
		if current == nil {
			continue
		}
		if strings.TrimSpace(line) == "" || !strings.HasPrefix(line, "    ") {
			flush()
			continue
		}
		*current = append(*current, line)
	}
	flush()
	return entries
}
