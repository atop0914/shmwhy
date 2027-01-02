GO ?= go
BIN := shmwhy
PKG := ./cmd/$(BIN)

# The five targets a release must compile for. The reader is Linux-only, so a
# build-tag mistake shows up as a failed cross-build instead of a silent empty
# report on somebody's laptop.
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

# Fuzz targets: the parsers that decide what the report may claim. Each runs
# for FUZZTIME (short by default). Deliberately not part of `make check`: CI
# should not spend minutes mutating inputs, but a local run must be one
# command. Without -fuzz the same functions run as ordinary seed tests.
FUZZTIME ?= 5s
FUZZ_TARGETS := \
	FuzzParseShmTable:./internal/sysvipc \
	FuzzParseSemTable:./internal/sysvipc \
	FuzzParseMsgTable:./internal/sysvipc \
	FuzzParseKernelSem:./internal/limits \
	FuzzParseStrictJSON:./internal/jsonschema \
	FuzzParseSYSV:./internal/maps

# Benchmarks are a development measurement, not a gate: a shared CI runner
# cannot tell a real regression from a noisy neighbour, and a wall-clock
# threshold in CI gets lowered until it only measures the runner. Every
# benchmark asserts its fixture parsed to the expected shape before the timer
# starts (see the check*Bench helpers and their tests), so a rejected input
# cannot be timed as a suspiciously fast answer. Deliberately not part of
# `make check` or CI.
BENCHTIME ?= 200ms
BENCH_PKGS := ./internal/sysvipc ./internal/limits ./internal/tmpfs ./internal/maps ./internal/jsonschema ./internal/procfs

.PHONY: all fmt fmt-check vet test race lint deps-check docs-check build build-check check fuzz bench readme release-check clean

all: fmt-check vet test

fmt:
	gofmt -s -w $$(find . -name '*.go' -not -path './.git/*')

# A tree gofmt cannot parse is not "formatted": `out=$$(gofmt -l ...)` throws
# away both the exit status and stderr, so a syntax error would print clean.
fmt-check:
	@tmp=$$(mktemp); \
	if ! gofmt -s -l $$(find . -name '*.go' -not -path './.git/*') >$$tmp 2>&1; then \
		echo "gofmt could not read the tree:"; sed 's/^/  /' $$tmp; rm -f $$tmp; exit 1; \
	fi; \
	if [ -s $$tmp ]; then \
		echo "unformatted:"; sed 's/^/  /' $$tmp; rm -f $$tmp; exit 1; \
	fi; \
	rm -f $$tmp
	@echo "gofmt: clean"

vet:
	$(GO) vet ./...

test:
	$(GO) test -count=1 ./...

race:
	$(GO) test -count=1 -race ./...

lint:
	golangci-lint run ./...

# Zero third-party dependencies is a promise, not a preference: it is what
# makes `go install` work with nothing but a Go toolchain.
deps-check:
	@n=$$($(GO) list -m all | tail -n +2 | wc -l | tr -d ' '); \
	echo "deps=$$n"; test "$$n" = "0"

# The JSON contract and the Go output structs are checked against each other
# in both directions; any drift or malformed contract exits non-zero.
docs-check:
	$(GO) run ./internal/jsonschema/docscheck

build:
	$(GO) build -trimpath -o bin/$(BIN) $(PKG)

# Compile-only across platforms: the failure this catches is a build tag that
# excludes every file, or a platform-only syscall in shared code.
build-check:
	@set -e; for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; \
		printf 'build %-14s' "$$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 $(GO) build -trimpath -o /dev/null $(PKG); \
		echo "ok"; \
	done

check: fmt-check vet deps-check docs-check build-check test

fuzz:
	@set -e; for t in $(FUZZ_TARGETS); do \
		name=$${t%%:*}; pkg=$${t#*:}; \
		printf 'fuzz %-22s %-26s ' "$$name" "$$pkg"; \
		log=/tmp/fuzz-$$name.log; \
		if $(GO) test -run='^$$' -fuzz="^$${name}$$" -fuzztime=$(FUZZTIME) "$$pkg" >$$log 2>&1; then \
			echo "ok  $$(grep -E '^fuzz: elapsed' $$log | tail -1)"; \
		else \
			echo FAIL; tail -30 $$log; exit 1; \
		fi; \
	done

bench:
	$(GO) test -run '^$$' -bench . -benchmem -benchtime=$(BENCHTIME) -count=1 $(BENCH_PKGS)

# Runs the commands README.md shows a user against a freshly built binary and
# asserts the exit status and the sentences that make the answer the answer.
# It needs no network and no root; live-kernel cases derive the expected exit
# code from the body so a non-root runner reporting unknown/exit 3 still
# passes, while wrong answers fail. The script self-tests its assertion layer
# first, so an expectation mutated to always pass turns it red.
readme:
	bash scripts/readme-rehearsal.sh

# The release-day gate: what a user installs must be what was released.
# Not part of `make check` or CI (it needs a tag, a pushed main and network
# for go install); run it on the release day and after the tag is pushed.
# The script self-tests its assertion layer first and fails closed.
release-check:
	bash scripts/release-check.sh

clean:
	rm -rf bin
