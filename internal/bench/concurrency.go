package bench

import (
	"fmt"
	"path/filepath"
	"sync"
)

// workersFor turns a requested concurrency into a usable one; anything below 1 means sequential.
func workersFor(requested int) int {
	if requested < 1 {
		return 1
	}
	return requested
}

// schedule runs one job per item with at most workers running at once, and returns the results in
// the order of the items. Wall time is what concurrency buys; the reported run must not depend on
// which case happened to finish first. The job receives the queue wait: the time from scheduling
// to the unit's start, measured on the phase clock.
//
// A fixed pool of workers takes the items in list order — the next index is handed out under a
// mutex — so the order the jobs start in is the order they are listed in, not whichever goroutine
// the scheduler happens to wake. Results still land at each item's own index, and one item
// panicking is recorded as a failed case like an agent that never ran.
func schedule[T any](items []T, workers int, job func(i int, item T, queueWait float64) Result) []Result {
	out := make([]Result, len(items))
	w := workersFor(workers)
	if w > len(items) {
		w = len(items)
	}
	scheduledAt := phaseNow()
	var mu sync.Mutex
	next := 0
	var wg sync.WaitGroup
	for range w {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if next >= len(items) {
					mu.Unlock()
					return
				}
				i := next
				next++
				mu.Unlock()
				queueWait := phaseNow().Sub(scheduledAt).Seconds()
				func() {
					// One case must never take the run down: a crash is recorded like a failed agent.
					defer func() {
						if r := recover(); r != nil {
							out[i] = Result{Case: caseName(items[i]), Failed: true, FailReason: fmt.Sprintf("panic: %v", r)}
						}
					}()
					out[i] = job(i, items[i], queueWait)
				}()
			}
		}()
	}
	wg.Wait()
	return out
}

// caseName is the best label available for an item the job never got to name.
func caseName(item any) string {
	switch v := item.(type) {
	case string:
		return filepath.Base(v)
	default:
		return fmt.Sprint(v)
	}
}
