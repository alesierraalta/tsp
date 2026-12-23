package bench

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// Running cases side by side must not change what the run reports: the aggregate is ordered by
// case, not by whichever finished first.
func TestScheduleKeepsCaseOrderWhateverTheCompletionOrder(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e"}
	for _, workers := range []int{1, 2, 5, 9} {
		var mu sync.Mutex
		var started int
		var peak int
		got := schedule(names, workers, func(i int, name string, queueWait float64) Result {
			mu.Lock()
			started++
			if started > peak {
				peak = started
			}
			mu.Unlock()
			defer func() { mu.Lock(); started--; mu.Unlock() }()
			return Result{Case: name, Run: i}
		})
		if len(got) != len(names) {
			t.Fatalf("workers %d: %d results", workers, len(got))
		}
		for i, r := range got {
			if r.Case != names[i] || r.Run != i {
				t.Fatalf("workers %d: result %d is %+v", workers, i, r)
			}
		}
		if want := min(workers, len(names)); peak > want {
			t.Fatalf("workers %d: %d ran at once", workers, peak)
		}
	}
}

// One case blowing up must not take the others down or leave a hole in the aggregate: it is
// recorded as a failed case, exactly like an agent that never ran.
func TestScheduleSurvivesACaseThatPanics(t *testing.T) {
	got := schedule([]string{"a", "b", "c"}, 3, func(i int, name string, queueWait float64) Result {
		if name == "b" {
			panic("boom")
		}
		return Result{Case: name, Found: 1}
	})
	if len(got) != 3 {
		t.Fatalf("%d results", len(got))
	}
	if got[0].Found != 1 || got[2].Found != 1 {
		t.Fatalf("the other cases must survive: %+v", got)
	}
	if !got[1].Failed || got[1].Case != "b" {
		t.Fatalf("the panicking case must be recorded as failed: %+v", got[1])
	}
	if !strings.Contains(got[1].FailReason, "boom") {
		t.Fatalf("the reason must say what happened: %q", got[1].FailReason)
	}
}

// Workers take the items in list order: with one worker the start order is exact, and with several
// the first wave is the first items in list order and each freed worker takes the next one. The
// assertion is on the order the jobs start in, never on timing.
func TestScheduleTakesItemsInListOrder(t *testing.T) {
	items := []string{"a", "b", "c", "d", "e"}
	for _, workers := range []int{1, 3} {
		t.Run(fmt.Sprintf("workers=%d", workers), func(t *testing.T) {
			var mu sync.Mutex
			var started []string
			release := make(chan struct{})
			done := make(chan []Result)
			go func() {
				done <- schedule(items, workers, func(i int, item string, queueWait float64) Result {
					mu.Lock()
					started = append(started, item)
					mu.Unlock()
					<-release
					return Result{Case: item, Run: i}
				})
			}()
			firstWave := min(workers, len(items))
			waitForStarted(t, &mu, &started, firstWave)
			mu.Lock()
			wave := append([]string(nil), started...)
			mu.Unlock()
			if !sameStringSet(wave, items[:firstWave]) {
				t.Fatalf("workers %d: first wave %v, want %v", workers, wave, items[:firstWave])
			}
			for k := firstWave; k < len(items); k++ {
				release <- struct{}{}
				waitForStarted(t, &mu, &started, k+1)
				mu.Lock()
				next := started[k]
				mu.Unlock()
				if next != items[k] {
					t.Fatalf("workers %d: start %d = %s, want %s", workers, k, next, items[k])
				}
			}
			for range firstWave {
				release <- struct{}{}
			}
			got := <-done
			for i, r := range got {
				if r.Case != items[i] || r.Run != i {
					t.Fatalf("workers %d: result %d = %+v, want input order", workers, i, r)
				}
			}
		})
	}
}

// waitForStarted blocks until n jobs have started, so a test can observe the start order without
// asserting on timing.
func waitForStarted(t *testing.T, mu *sync.Mutex, started *[]string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		got := len(*started)
		mu.Unlock()
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d starts, got %d", n, got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// sameStringSet reports whether two slices hold the same strings with the same multiplicities.
func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := map[string]int{}
	for _, s := range a {
		counts[s]++
	}
	for _, s := range b {
		counts[s]--
	}
	for _, c := range counts {
		if c != 0 {
			return false
		}
	}
	return true
}

func TestWorkersFor(t *testing.T) {
	cases := map[int]int{0: 1, -3: 1, 1: 1, 4: 4}
	keys := make([]int, 0, len(cases))
	for k := range cases {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	for _, in := range keys {
		if got := workersFor(in); got != cases[in] {
			t.Errorf("workersFor(%d) = %d, want %d", in, got, cases[in])
		}
	}
}
