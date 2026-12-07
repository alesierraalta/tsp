package assets

import (
	"io/fs"
	"strings"
)

// FrontmatterAuthor extracts metadata.author (or top-level author) from a SKILL.md frontmatter block.
func FrontmatterAuthor(data []byte) string {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return ""
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return ""
	}
	fm := rest[:end]

	inMetadata := false
	topAuthor := ""
	for _, line := range strings.Split(fm, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		isIndented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		if !isIndented {
			inMetadata = trimmed == "metadata:"
			if val, ok := parseYAMLKeyValue(trimmed, "author"); ok {
				topAuthor = val
			}
			continue
		}
		if inMetadata {
			if val, ok := parseYAMLKeyValue(trimmed, "author"); ok {
				return val
			}
		}
	}
	return topAuthor
}

func parseYAMLKeyValue(line, key string) (string, bool) {
	prefix := key + ":"
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	val := strings.TrimSpace(line[len(prefix):])
	if len(val) >= 2 {
		if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
			val = val[1 : len(val)-1]
		}
	}
	return strings.TrimSpace(val), val != ""
}

// ForeignSkillAuthor reports whether diskSkillMD belongs to a different author than the embedded
// skill of the same name.
func ForeignSkillAuthor(skillName string, diskSkillMD []byte) (string, bool) {
	embedded, err := fs.ReadFile(Skills(), skillName+"/SKILL.md")
	if err != nil {
		return "", false
	}
	embeddedAuthor := FrontmatterAuthor(embedded)
	diskAuthor := FrontmatterAuthor(diskSkillMD)
	if embeddedAuthor == "" || diskAuthor == "" || diskAuthor == embeddedAuthor {
		return "", false
	}
	return diskAuthor, true
}
