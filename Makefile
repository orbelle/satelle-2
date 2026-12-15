.PHONY: build build-server dist dist-server test release-check check
.DEFAULT_GOAL := test

VERSION := $(shell sed -n 's/^satelle-hub\.version:[[:space:]]*//p' .version)
# COMMIT is the Git commit the binary is built from: satelle status and tui
# compare it with the member's main (satelle help commands).
COMMIT := $(shell git rev-parse HEAD 2>/dev/null)

build:
	@test -n "$(VERSION)" || { echo "no satelle-hub.version in .version" >&2; exit 1; }
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.Version=$(VERSION) -X main.Commit=$(COMMIT)" -o bin/ ./cmd/satelle

build-server: build

dist:
	go run ./cmd/dist

dist-server:
	go run ./cmd/dist -server

test:
	go test -count=1 ./...

release-check:
	go run ./cmd/check-goals

# check runs what the forge runs (gofmt, vet, JSON test run, check-goals) and
# exits non-zero on the first failure.
check:
	@bad=$$(gofmt -l .); test -z "$$bad" || { echo "gofmt needed:" >&2; echo "$$bad" >&2; exit 1; }
	go vet ./...
	@out=$$(mktemp); trap 'rm -f "$$out"' EXIT; \
	go test -count=1 -timeout 25m -json ./... > "$$out" || { echo "CHECK FAILED: go test" >&2; exit 1; }; \
	go run ./cmd/check-goals "$$out" || { echo "CHECK FAILED: check-goals" >&2; exit 1; }
