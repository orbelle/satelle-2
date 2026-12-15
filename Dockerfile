FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -o /satelle ./cmd/satelle

FROM scratch
COPY --from=build /satelle /satelle
USER 10001:10001
EXPOSE 8443
ENTRYPOINT ["/satelle", "hub", "serve"]
CMD ["--addr", ":8443", "--data", "/data", "--tls-cert", "/tls/cert.pem", "--tls-key", "/tls/key.pem"]
