#!/bin/sh
set -eu

out=${1:?usage: build-satelle-site.sh OUT}
version=${VERSION:-$(go run ./cmd/dist -version)}
commit=${COMMIT:-$(git rev-parse --verify --quiet 'HEAD^{commit}' 2>/dev/null || true)}
CGO_ENABLED=0 go build -trimpath -buildvcs=false \
	-ldflags "-X main.Version=$version -X main.Commit=$commit" \
	-o "$out" ./cmd/satelle-site
