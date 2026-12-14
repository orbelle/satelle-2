.PHONY: build test release-check
.DEFAULT_GOAL := test

build:
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -o bin/ ./cmd/satelle ./cmd/satelle-server-2

test:
	go test -count=1 ./...

release-check:
	go run ./cmd/check-goals
