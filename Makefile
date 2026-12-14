.PHONY: test release-check

test:
	go test -count=1 ./...

release-check:
	go run ./cmd/check-goals
