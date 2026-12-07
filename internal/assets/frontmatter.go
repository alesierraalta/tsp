package assets

import (
	"io/fs"
	"strings"
)

// FrontmatterAuthor extracts metadata.author (or top-level author) from a SKILL.md frontmatter
// block. It accepts a UTF-8 BOM, leading blank lines and delimiters with trailing spaces, strips
// YAML inline comments, and unquotes a quoted value. A folded or literal block scalar is a shape
// this reader does not interpret, so it answers "" — the no-author behaviour — rather than
// guessing at a name from the indented block below it.
func FrontmatterAuthor(data []byte) string {
	text := strings.TrimPrefix(string(data), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	if start >= len(lines) || strings.TrimSpace(lines[start]) != "---" {
		return ""
	}
	end := -1
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return ""
	}
	return authorFromLines(lines[start+1 : end])
}

func authorFromLines(lines []string) string {
	inMetadata := false
	topAuthor := ""
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, value, ok := yamlPair(trimmed)
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		if !indented {
			inMetadata = ok && key == "metadata"
			if ok && key == "author" {
				topAuthor = value
			}
			continue
		}
		if inMetadata && ok && key == "author" {
			return value
		}
	}
	return topAuthor
}

// yamlPair splits "key: value" the way the frontmatter subset uses it: the first colon ends the
// key, and everything after it is one scalar.
func yamlPair(line string) (string, string, bool) {
	colon := strings.Index(line, ":")
	if colon < 0 {
		return "", "", false
	}
	return strings.TrimSpace(line[:colon]), yamlScalar(line[colon+1:]), true
}

// yamlScalar answers the value a plain YAML scalar carries. Quoted values are unquoted, a trailing
// inline comment is dropped, and a block scalar indicator means the value is not a single name.
func yamlScalar(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	switch value[0] {
	case '"', '\'':
		return unquoteYAML(value)
	case '>', '|':
		return ""
	}
	return stripYAMLComment(value)
}

func unquoteYAML(value string) string {
	quote := value[0]
	var b strings.Builder
	for i := 1; i < len(value); i++ {
		c := value[i]
		if quote == '"' && c == '\\' && i+1 < len(value) {
			i++
			b.WriteByte(value[i])
			continue
		}
		if c == quote {
			// YAML escapes a single quote inside a single-quoted scalar by doubling it.
			if quote == '\'' && i+1 < len(value) && value[i+1] == '\'' {
				b.WriteByte('\'')
				i++
				continue
			}
			rest := strings.TrimSpace(value[i+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return ""
			}
			return strings.TrimSpace(b.String())
		}
		b.WriteByte(c)
	}
	return ""
}

// stripYAMLComment cuts an inline comment: a '#' starts one at the beginning of the value or after
// whitespace, so a bare "jane#user" keeps its hash.
func stripYAMLComment(value string) string {
	for i := 0; i < len(value); i++ {
		if value[i] == '#' && (i == 0 || value[i-1] == ' ' || value[i-1] == '\t') {
			return strings.TrimSpace(value[:i])
		}
	}
	return strings.TrimSpace(value)
}

func normalizeAuthor(author string) string {
	return strings.ToLower(strings.TrimSpace(author))
}

// ForeignAuthor reports whether author is a definite author this build does not ship. An empty
// author is unknown, never foreign: a SKILL.md that names nobody is not evidence about ownership.
func ForeignAuthor(author string) bool {
	key := normalizeAuthor(author)
	if key == "" {
		return false
	}
	for _, name := range SkillNames() {
		embedded, err := fs.ReadFile(Skills(), name+"/SKILL.md")
		if err != nil {
			continue
		}
		if normalizeAuthor(FrontmatterAuthor(embedded)) == key {
			return false
		}
	}
	return true
}

// ForeignSkillAuthor reports whether diskSkillMD belongs to a different author than the embedded
// skill of the same name. The comparison trims and folds case, because a handler that rewrites
// the frontmatter may not preserve either.
func ForeignSkillAuthor(skillName string, diskSkillMD []byte) (string, bool) {
	embedded, err := fs.ReadFile(Skills(), skillName+"/SKILL.md")
	if err != nil {
		return "", false
	}
	embeddedAuthor := normalizeAuthor(FrontmatterAuthor(embedded))
	disk := FrontmatterAuthor(diskSkillMD)
	diskAuthor := normalizeAuthor(disk)
	if embeddedAuthor == "" || diskAuthor == "" || diskAuthor == embeddedAuthor {
		return "", false
	}
	return strings.TrimSpace(disk), true
}
