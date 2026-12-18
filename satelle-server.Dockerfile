# satelle-server image (SPEC 17.3): the satelle.dev server with sign-in. The
# hosted image is built from this file by satelle-2-infra's
# scripts/build-image.sh; this repository builds and pushes no image. The root
# Dockerfile (satelle-hub) is separate.
FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG COMMIT=""
RUN v="$(sed -n 's/^satelle-server\.version:[[:space:]]*//p' .version)" && \
    test -n "$v" && \
    CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.Version=${v} -X main.Commit=${COMMIT}" -o /satelle-server ./cmd/satelle-server

FROM scratch
# CA roots for outbound HTTPS to the OpenID Connect provider.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /satelle-server /satelle-server
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/satelle-server", "serve"]
CMD ["--behind-proxy", "--addr", "private:8080", "--data", "/data"]
