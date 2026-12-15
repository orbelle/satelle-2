.PHONY: build build-server dist dist-server test release-check
.DEFAULT_GOAL := test

build:
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -o bin/ ./cmd/satelle

build-server:
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -o bin/ ./cmd/satelle-server-2

dist:
	go run ./cmd/dist

dist-server:
	go run ./cmd/dist -server

test:
	go test -count=1 ./...

release-check:
	go run ./cmd/check-goals
