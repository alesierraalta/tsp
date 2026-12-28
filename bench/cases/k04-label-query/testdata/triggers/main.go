package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"

	"labelquery/selector"
)

var matcher = regexp.MustCompile(`^([A-Za-z_]\w*)(=~|!=|=)("(?:[^"\\]|\\.)*")`)

// labels lists the matchers a reader of the selector syntax would find.
func labels(query string) []string {
	rest := query[1 : len(query)-1]
	var out []string
	for rest != "" {
		m := matcher.FindStringSubmatch(rest)
		if m == nil {
			return append(out, "syntax error")
		}
		if _, err := strconv.Unquote(m[3]); err != nil {
			return append(out, "syntax error")
		}
		out = append(out, m[1]+m[2])
		rest = rest[len(m[0]):]
		if rest != "" && rest[0] == ',' {
			rest = rest[1:]
		}
	}
	return out
}

func main() {
	b := selector.NewBuilder()
	build := func(values ...string) string {
		q, err := b.Build([]selector.Filter{{Label: "env", Op: selector.In, Values: values}})
		if err != nil {
			return "rejected"
		}
		return q
	}
	switch os.Args[1] {
	case "D1":
		q := build(`x",team=~".*`)
		fmt.Printf("D1 one env filter, value x\",team=~\".* -> %s matchers=%q\n", q, labels(q))
	case "D2":
		build("a,b")
		fmt.Printf("D2 env in [\"a,b\"] then env in [\"a\",\"b\"] -> %s\n", build("a", "b"))
	}
}
