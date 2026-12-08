package bench

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strings"
)

// unexpectedClaudeSkill returns the first skill name loaded or called in a Claude Code stream-json transcript
// that the arm's configMode was not given, or "" when the transcript is clean (or the arm is operator-owned).
// Only ConfigInherited and ConfigCustom opt out explicitly; empty "" and unknown modes default to the
// strictest set (none) so a Claude run without an explicit opt-out cannot silently bypass the guard.
func unexpectedClaudeSkill(transcript []byte, configMode string) string {
	if len(transcript) == 0 {
		return ""
	}
	var given map[string]bool
	switch configMode {
	case ConfigInherited, ConfigCustom:
		return ""
	case ConfigBench, ConfigProduct:
		given = map[string]bool{BenchSkill: true}
	case ConfigBenchAll:
		given = embeddedSkillNameSet()
	case ConfigNone, "":
		given = map[string]bool{}
	default:
		given = map[string]bool{}
	}
	embedded := embeddedSkillNameSet()

	reader := bufio.NewReaderSize(bytes.NewReader(transcript), 64*1024)
	for {
		rawLine, readErr := reader.ReadBytes('\n')
		line := strings.TrimSpace(string(rawLine))
		if line != "" && strings.HasPrefix(line, "{") {
			if skill := checkTranscriptLine([]byte(line), embedded, given); skill != "" {
				return skill
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return ""
		}
	}
	return ""
}

func checkTranscriptLine(line []byte, embedded, given map[string]bool) string {
	var ev struct {
		Type     string            `json:"type"`
		Subtype  string            `json:"subtype"`
		Skills   []string          `json:"skills"`
		Commands []json.RawMessage `json:"commands"`
		Message  struct {
			Content []json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(line, &ev); err != nil {
		return ""
	}
	if ev.Type == "system" && ev.Subtype == "init" {
		for _, s := range ev.Skills {
			norm := normalizeSkillName(s)
			if bare := bareSkillName(norm); embedded[bare] && !given[norm] {
				return norm
			}
		}
	}
	if ev.Type == "system" && ev.Subtype == "commands_changed" {
		for _, raw := range ev.Commands {
			var name string
			if err := json.Unmarshal(raw, &name); err == nil {
				norm := normalizeSkillName(name)
				if bare := bareSkillName(norm); embedded[bare] && !given[norm] {
					return norm
				}
				continue
			}
			var cmd struct {
				Name    string   `json:"name"`
				Aliases []string `json:"aliases"`
				Builtin bool     `json:"builtin"`
			}
			if err := json.Unmarshal(raw, &cmd); err == nil && !cmd.Builtin {
				norm := normalizeSkillName(cmd.Name)
				if bare := bareSkillName(norm); embedded[bare] && !given[norm] {
					return norm
				}
				for _, alias := range cmd.Aliases {
					normAlias := normalizeSkillName(alias)
					if bare := bareSkillName(normAlias); embedded[bare] && !given[normAlias] {
						return normAlias
					}
				}
			}
		}
	}
	if ev.Type == "assistant" {
		for _, raw := range ev.Message.Content {
			var c struct {
				Type  string `json:"type"`
				Name  string `json:"name"`
				Input struct {
					Skill string `json:"skill"`
				} `json:"input"`
			}
			if err := json.Unmarshal(raw, &c); err != nil {
				continue
			}
			if c.Type == "tool_use" && c.Name == "Skill" {
				skill := normalizeSkillName(c.Input.Skill)
				if skill != "" && !given[skill] {
					return skill
				}
			}
		}
	}
	return ""
}

func normalizeSkillName(s string) string {
	return strings.TrimPrefix(strings.TrimSpace(s), "/")
}

func bareSkillName(s string) string {
	s = normalizeSkillName(s)
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		return s[idx+1:]
	}
	return s
}

func embeddedSkillNameSet() map[string]bool {
	out := map[string]bool{}
	files, err := embeddedSkillFiles(".")
	if err != nil {
		return out
	}
	for p := range files {
		if name := strings.Split(p, "/")[0]; name != "" {
			out[name] = true
		}
	}
	return out
}
