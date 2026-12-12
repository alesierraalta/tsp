.PHONY: build test mutants vet verify-upgrade skill-selftest

# The commit git reports for this tree, stamped into the binary because Go's own stamp misses a
# linked worktree and, nested in another repository, names that repository's commit (#157).
# Only when this directory is the checkout's root: a tree without its own git inside another
# repository would otherwise read that repository's commit too, so it stays empty and falls back.
ifeq ($(shell git rev-parse --show-toplevel 2>/dev/null),$(realpath $(CURDIR)))
COMMIT := $(shell git rev-parse HEAD)$(shell test -n "$$(git status --porcelain)" && echo +dirty)
endif

build:
	go build -ldflags "-X github.com/alesierraalta/tsp/internal/buildinfo.Commit=$(COMMIT)" -o bin/tsp ./cmd/tsp

test: skill-selftest
	go test ./... -count=1

mutants:
	go run ./tools/mutants

vet:
	@# gofmt over the module's packages, not the whole tree: a bench run leaves Go workspaces under
	@# bench/results (gitignored) whose formatting is the corpus's business, and "gofmt -l ." fails on them.
	test -z "$$(gofmt -l $$(go list -f '{{.Dir}}' ./...))" && go vet ./...

# Upgrade smoke check (#668): OLD is a binary built from v0.9.15, NEW the candidate build.
verify-upgrade:
	@if [ -z "$(OLD)" ] || [ -z "$(NEW)" ]; then \
		echo 'usage: make verify-upgrade OLD=<0.9.15 tsp> NEW=<candidate tsp>' >&2; exit 2; \
	fi
	@./scripts/verify-upgrade.sh "$(OLD)" "$(NEW)"

# The measure-change skill ships a shell runner whose contract is its exit codes (0 identical,
# 1 differ, 2 setup failure, 3 both sides failed the same way). Nothing else executes it, so it is
# asserted here, before the long suite: an edit that breaks the runner fails in a second. A branch
# that does not carry the skill yet skips instead of failing.
skill-selftest:
	@script=.claude/skills/measure-change/assets/selftest.sh; \
	if [ -x "$$script" ]; then "$$script"; else echo "skill-selftest: skipped, no $$script"; fi
