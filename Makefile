GO ?= go
BIN := shmwhy
PKG := ./cmd/$(BIN)

# The five targets a release must compile for. The reader is Linux-only, so a
# build-tag mistake shows up as a failed cross-build instead of a silent empty
# report on somebody's laptop.
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

.PHONY: all fmt fmt-check vet test race lint deps-check docs-check build build-check check clean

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

clean:
	rm -rf bin
