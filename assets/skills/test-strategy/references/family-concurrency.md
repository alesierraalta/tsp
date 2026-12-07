# Concurrency Defect Guide

Load only when the change touches shared state across goroutines, threads, async tasks, or processes.

## What Defects Look Like
- **Data races**: unsynchronized read/write to shared maps, slices, counters, or fields.
- **Lost updates / check-then-act**: concurrent workers pass a guard together and overwrite or double-commit.
- **Deadlocks / lock-order inversions**: locks acquired in opposite orders, or held across blocking calls/callbacks.
- **Leaks & hangs**: blocked channels, missing cancellation, or unjoined workers on error/timeout.

## Making Them Reproducible
- **Race detector**: run with the runtime race detector so unsynchronized access fails deterministically.
- **Repeated bursts**: loop the concurrent scenario (`-count=50` or 50–100 iterations).
- **Barriers / latches**: gate all workers (`sync.WaitGroup`, `Promise.all`, `threading.Barrier`) to force interleavings.
- **Timeouts on hangs**: wrap tests in short deadlines (`context.WithTimeout`, `AbortSignal.timeout`, `asyncio.wait_for`).

## Commands
- **Go**: `go test -race -count=50 -timeout=30s ./...`
- **Node**: `node --test --test-concurrency=4` (burst with `Promise.all`)
- **Python**: `pytest -q` (`threading.Barrier` / `asyncio.wait_for(..., timeout=2)`)
