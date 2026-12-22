FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG COMMIT=""
ARG VERSION=""
RUN sh scripts/build-satelle-hub.sh /satelle-hub

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /satelle-hub /satelle-hub
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/satelle-hub", "serve"]
CMD ["--behind-proxy", "--addr", "private:8080", "--metrics-addr", "private:9091"]
