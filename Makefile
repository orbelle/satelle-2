.PHONY: build build-server build-site dist dist-server dist-release test test-postgres release-check check
.DEFAULT_GOAL := test

LINE := $(shell sed -n 's/^satelle-hub\.version:[[:space:]]*//p' .version)
VERSION = $(shell go run ./cmd/dist -version)
# COMMIT is the Git commit the binary is built from: satelle status and tui
# compare it with the member's main (satelle help commands).
COMMIT := $(shell git rev-parse HEAD 2>/dev/null)

build:
	@test -n "$(LINE)" || { echo "no satelle-hub.version in .version" >&2; exit 1; }
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.Version=$(VERSION) -X main.Commit=$(COMMIT)" -o bin/ ./cmd/satelle

build-server: build

# build-site builds satelle-site, the public site (SPEC 17.4.2), stamped from
# satelle-site.version. Its docs pages read the help package directly, so
# there is nothing to generate first.
SITE_VERSION := $(shell sed -n 's/^satelle-site\.version:[[:space:]]*//p' .version)
build-site:
	@test -n "$(SITE_VERSION)" || { echo "no satelle-site.version in .version" >&2; exit 1; }
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.Version=$(SITE_VERSION) -X main.Commit=$(COMMIT)" -o bin/ ./cmd/satelle-site

dist:
	go run ./cmd/dist

dist-server:
	go run ./cmd/dist -server

# dist-release builds what the release workflow publishes (raw satelle
# binaries for linux and darwin, amd64 and arm64, stamped "release", plus
# install.sh and SHA256SUMS) into dist-release/. It checks .version and its
# tag first and never publishes (docs/RUN.md, Publish a release).
dist-release:
	go run ./cmd/dist -release -out dist-release

test:
	go test -count=1 ./...

# test-postgres runs the Postgres tests (the sign-in store and the ledger) against
# SATELLE_TEST_POSTGRES_URL, or else a throwaway postgres:17-alpine container
# on a free port, removed afterwards (README, Local checks).
test-postgres:
	go run ./cmd/with-postgres go test -count=1 ./internal/pgtest ./server/...

release-check:
	go run ./cmd/check-goals

# check runs what the forge runs (gofmt, vet, JSON test run under the race
# detector, check-goals) and exits non-zero on the first failure. The test run
# gets Postgres as test-postgres does. The suite runs in a few minutes under
# -race on a 16-thread host (docs/RUN.md); the 15 minute timeout leaves room
# for a host shared with other stories.
check:
	@bad=$$(gofmt -l .); test -z "$$bad" || { echo "gofmt needed:" >&2; echo "$$bad" >&2; exit 1; }
	go vet ./...
	@out=$$(mktemp); trap 'rm -f "$$out"' EXIT; \
	go run ./cmd/with-postgres go test -race -count=1 -timeout 15m -json ./... > "$$out" || { echo "CHECK FAILED: go test" >&2; \
		echo "failed tests and packages:" >&2; \
		grep -E '"Action":"fail"' "$$out" | cut -c1-300 | head -40 >&2; \
		echo "failure output:" >&2; \
		grep -E -- '--- FAIL|^FAIL|panic:|timed out|_test\.go:[0-9]+|DATA RACE|build failed|cannot |undefined:' "$$out" | cut -c1-600 | head -120 >&2; \
		exit 1; }; \
	go run ./cmd/check-goals "$$out" || { echo "CHECK FAILED: check-goals" >&2; exit 1; }
