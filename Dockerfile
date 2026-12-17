FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN v="$(sed -n 's/^satelle-hub\.version:[[:space:]]*//p' .version)" && \
    test -n "$v" && \
    CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.Version=${v}.0-dev" -o /satelle ./cmd/satelle

FROM scratch
COPY --from=build /satelle /satelle
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/satelle", "hub", "serve"]
CMD ["--behind-proxy", "--addr", "private:8080", "--data", "/data"]
