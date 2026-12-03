# Change impact first: how it runs

A change to shared code (a helper, a parser, an option) reaches behaviour the request never named. A sweep that starts
from the changed file spends its budget there and runs out before it reaches the callers, and the caller nobody edited
is where an unrequested behaviour change hides. So the order is: list what depends on the change, probe those first,
and say which were probed.

## 1. List the dependants

```sh
tsp impact --base origin/main
```

`tsp impact` reads the symbols the change touches against `--base` (the function or method around every changed line
of a Go, JavaScript/TypeScript or Python source file) and lists every caller of each. Callers the diff did not touch
are marked `unchanged` and come first; then public ones (exported, or under a command or route directory). Test files
are checks, not dependants, and are never listed.

The callers come from the project's CodeGraph index when it has one (`.codegraph/` and the `codegraph` CLI). Without
one, a whole-word text search is the fallback, and the report's `source` line says so: a text search can name a caller
that only mentions the symbol, so read each one before trusting it.

## 2. Probe them before the changed file

Rank the plan's targets by this list: every `unchanged` dependant gets a target row and a probe through its own public
interface, before the sweep spends more on the changed file. A dependant that cannot be probed in the budget stays in
the plan as an unrun row, never silently dropped.

## 3. Report checked and unchecked

Write the dependants already probed into a file, one per line as `path:name` (a bare name counts only when no other
dependant shares it, so a homonym nobody probed is never reported checked), and pass it back:

```sh
tsp impact --base origin/main --checked probed.txt
```

The report lists checked and unchecked dependants apart. Exit 1 while any is unchecked, 0 once every one was probed,
and 2 when the change or some symbol's callers could not be read: an incomplete list is never an all-clear. The final report quotes the unchecked list as what this run did not cover.
