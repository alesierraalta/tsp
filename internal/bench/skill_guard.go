package bench

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
)

// unexpectedClaudeSkill returns the first skill name loaded or called in a Claude Code stream-json transcript
// that the arm's configMode was not given, or "" when the transcript is clean (or the arm is operator-owned).
func unexpectedClaudeSkill(transcript []byte, configMode string) string {
	if len(transcript) == 0 {
		return ""
	}
	var given map[string]bool
	switch configMode {
	case ConfigNone:
		given = map[string]bool{}
	case ConfigBench, ConfigProduct:
		given = map[string]bool{BenchSkill: true}
	case ConfigBenchAll:
		given = embeddedSkillNameSet()
	default:
		return ""
	}
	embedded := embeddedSkillNameSet()

	sc := bufio.NewScanner(bytes.NewReader(transcript))
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type    string   `json:"type"`
			Subtype string   `json:"subtype"`
			Skills  []string `json:"skills"`
			Message struct {
				Content []struct {
					Type  string `json:"type"`
					Name  string `json:"name"`
					Input struct {
						Skill string `json:"skill"`
					} `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Type == "system" && ev.Subtype == "init" {
			for _, s := range ev.Skills {
				if embedded[s] && !given[s] {
					return s
				}
			}
		}
		if ev.Type == "assistant" {
			for _, c := range ev.Message.Content {
				if c.Type == "tool_use" && c.Name == "Skill" {
					skill := strings.TrimSpace(c.Input.Skill)
					if skill != "" && !given[skill] {
						return skill
					}
				}
			}
		}
	}
	return ""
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
