package selector

import (
	"regexp"
	"strconv"
	"strings"
)

func render(f Filter) string {
	switch f.Op {
	case Eq:
		return f.Label + "=" + strconv.Quote(f.Values[0])
	case NotEq:
		return f.Label + "!=" + strconv.Quote(f.Values[0])
	default:
		return f.Label + `=~"` + alternation(f.Values) + `"`
	}
}

// alternation is a pattern that matches any of the values.
func alternation(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = regexp.QuoteMeta(v)
	}
	pattern := strings.Join(quoted, "|")
	return strings.ReplaceAll(pattern, `\`, `\\`)
}
