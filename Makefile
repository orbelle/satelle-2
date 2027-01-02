.PHONY: build build-server dist dist-server dist-release test test-postgres shots pictures behaviours overlap measure-pages measure-open measure-live check
.DEFAULT_GOAL := test

LINE := $(shell sed -n 's/^satelle-hub\.version:[[:space:]]*//p' .version)
VERSION = $(shell go run ./cmd/dist -version)
# COMMIT is the Git commit the binary is built from.
COMMIT := $(shell git rev-parse HEAD 2>/dev/null)

build:
	@test -n "$(LINE)" || { echo "no satelle-hub.version in .version" >&2; exit 1; }
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.Version=$(VERSION) -X main.Commit=$(COMMIT)" -o bin/ ./cmd/satelle

build-server:
	@test -n "$(LINE)" || { echo "no satelle-hub.version in .version" >&2; exit 1; }
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.Version=$(VERSION) -X main.Commit=$(COMMIT)" -o bin/ ./cmd/satelle-hub ./cmd/satelle-server

dist:
	go run ./cmd/dist

dist-server:
	go run ./cmd/dist -server

dist-release:
	go run ./cmd/dist -release -out dist-release

test:
	go test -count=1 ./...

test-postgres:
	go run ./cmd/with-postgres go test -count=1 ./internal/pgtest ./cloud/...

shots:
	SATELLE_TEST_SHOTS=$(CURDIR)/shots go test -count=1 -run '^TestTheListIsReadableAC5$$' ./cloud/pages
	@echo $(CURDIR)/shots/*.png

behaviours:
	@go run ./cmd/behaviours

overlap:
	@go run ./cmd/with-postgres go run ./cmd/overlap $(PACKAGES)

measure-pages:
	@MEASURED_LEDGER="$(abspath $(LEDGER))" MEASURED_SERVER="$(abspath $(SERVER))" go run ./cmd/with-postgres go test -tags perf -count=1 -timeout 12h -v \
		-run '^TestThePagesOfAFactoryAreMeasuredUnderTheCallsOfItsMachines$$' ./cloud/web

measure-open:
	@MEASURED_SERVER="$(abspath $(SERVER))" go run ./cmd/with-postgres go test -tags perf -count=1 -timeout 1h -v \
		-run '^TestOpenPagesAreMeasuredBeforeAndAfter$$' ./cloud/web

measure-live:
	@MEASURED_LEDGER="$(abspath $(LEDGER))" go run ./cmd/with-postgres go test -tags perf -count=1 -timeout 1h -v \
		-run '^TestTheLiveRowsOfABusyHourAreMeasured$$' ./cloud/web

pictures:
	SATELLE_TEST_PICTURES=1 go test -count=1 -run '^(TestActiveAndTheWaitingStoriesLookAsKept|TestEachKindOfRowLooksAsKeptClosedAndOpen)$$' ./cloud/pages

check:
	@bad=$$(gofmt -l .); test -z "$$bad" || { echo "gofmt needed:" >&2; echo "$$bad" >&2; exit 1; }
	go vet ./...
	go run ./cmd/with-postgres go test -count=1 -timeout 15m ./...
