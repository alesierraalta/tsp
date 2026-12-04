package impact

import (
	"fmt"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A git grep that fails (exit 2 and above) is no answer about callers: the report carries the error and exits 2, never
// the "every dependant checked" an empty list would read as. Exit 1 is git grep's "no match".
func TestTextSearchFailureIsNeverAnAllClear(t *testing.T) {
	fail := func(code string) func(args ...string) (string, error) {
		return func(args ...string) (string, error) {
			cmd := exec.Command("false")
			if code == "2" {
				cmd = exec.Command("sh", "-c", "exit 2")
			}
			out, err := cmd.Output()
			return string(out), err
		}
	}
	changed := []Symbol{{Name: "parseAmount", File: "src/price.js", Line: 1}}
	r := Build(t.TempDir(), changed, map[string]bool{}, Deps{Git: fail("2")})
	if Exit(r) != 2 || len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "parseAmount") {
		t.Fatalf("a failed search: exit %d, errors %v; want 2 naming the symbol", Exit(r), r.Errors)
	}
	r = Build(t.TempDir(), changed, map[string]bool{}, Deps{Git: fail("1")})
	if Exit(r) != 0 || len(r.Errors) != 0 {
		t.Fatalf("no match: exit %d, errors %v; want 0 and no error", Exit(r), r.Errors)
	}
}

func TestBuildConcurrentCallersBoundedAndOverlapping(t *testing.T) {
	changed := []Symbol{
		{Name: "symA", File: "a.go", Line: 1},
		{Name: "symB", File: "b.go", Line: 1},
		{Name: "symC", File: "c.go", Line: 1},
		{Name: "symD", File: "d.go", Line: 1},
		{Name: "symE", File: "e.go", Line: 1},
		{Name: "symF", File: "f.go", Line: 1},
	}

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	callers := func(symbol string) ([]Symbol, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		inFlight.Add(-1)
		return []Symbol{{Name: "callerOf" + symbol, File: "caller_" + symbol + ".go", Line: 10}}, nil
	}

	const bound = 3
	first := Build(t.TempDir(), changed, map[string]bool{}, Deps{
		Callers:     callers,
		Concurrency: bound,
	})
	if got := maxInFlight.Load(); got < 2 || got > bound {
		t.Fatalf("max concurrent Callers = %d; want >= 2 and <= %d", got, bound)
	}

	// Report order must be deterministic across runs.
	for i := 0; i < 3; i++ {
		again := Build(t.TempDir(), changed, map[string]bool{}, Deps{
			Callers:     callers,
			Concurrency: bound,
		})
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("run %d differed:\ngot:  %+v\nwant: %+v", i, again, first)
		}
	}
}

func TestBuildOneFailingQueryAmongManyExits2AndNamesSymbol(t *testing.T) {
	changed := []Symbol{
		{Name: "sym1", File: "a.go", Line: 1},
		{Name: "sym2", File: "b.go", Line: 1},
		{Name: "sym3", File: "c.go", Line: 1},
		{Name: "sym4", File: "d.go", Line: 1},
	}
	failGit := func(args ...string) (string, error) {
		out, err := exec.Command("sh", "-c", "exit 2").Output()
		return string(out), err
	}
	callers := func(symbol string) ([]Symbol, error) {
		if symbol == "sym2" {
			return nil, fmt.Errorf("codegraph boom")
		}
		return []Symbol{{Name: "caller_" + symbol, File: "x.go", Line: 5}}, nil
	}
	r := Build(t.TempDir(), changed, map[string]bool{}, Deps{
		Git:         failGit,
		Callers:     callers,
		Concurrency: 2,
	})
	if Exit(r) != 2 || len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "sym2") {
		t.Fatalf("one failing query: exit %d, errors %v; want 2 naming sym2", Exit(r), r.Errors)
	}
}

// Without an index every symbol is a text search, the path most repositories take: those searches share the same
// bounded pool, so they overlap instead of running one after another.
func TestBuildTextSearchesShareTheBoundedPool(t *testing.T) {
	changed := []Symbol{{Name: "symA", File: "a.go"}, {Name: "symB", File: "b.go"}, {Name: "symC", File: "c.go"}, {Name: "symD", File: "d.go"}}
	var inFlight, maxInFlight atomic.Int32
	git := func(args ...string) (string, error) {
		cur := inFlight.Add(1)
		for prev := maxInFlight.Load(); cur > prev && !maxInFlight.CompareAndSwap(prev, cur); prev = maxInFlight.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		inFlight.Add(-1)
		return "", nil
	}
	r := Build(t.TempDir(), changed, map[string]bool{}, Deps{Git: git, Concurrency: 3})
	if got := maxInFlight.Load(); got < 2 || got > 3 {
		t.Fatalf("max concurrent text searches = %d; want >= 2 and <= 3", got)
	}
	if len(r.Errors) != 0 {
		t.Fatalf("errors: %v", r.Errors)
	}
}

// Two files can change symbols that share a name; CodeGraph is asked about a name once, and both symbols get its answer.
func TestBuildAsksCodeGraphOncePerName(t *testing.T) {
	changed := []Symbol{{Name: "total", File: "a/total.go"}, {Name: "total", File: "b/total.go"}, {Name: "other", File: "c.go"}}
	var mu sync.Mutex
	asked := map[string]int{}
	callers := func(symbol string) ([]Symbol, error) {
		mu.Lock()
		asked[symbol]++
		mu.Unlock()
		return []Symbol{{Name: "use" + symbol, File: "use.go", Line: 3}}, nil
	}
	r := Build(t.TempDir(), changed, map[string]bool{}, Deps{Callers: callers, Concurrency: 3})
	if asked["total"] != 1 || asked["other"] != 1 {
		t.Fatalf("queries per name = %v; want one each", asked)
	}
	if len(r.Dependants) != 2 {
		t.Fatalf("dependants = %+v; want one per distinct name", r.Dependants)
	}
}
