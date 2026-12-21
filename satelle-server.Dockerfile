FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG COMMIT=""
ARG VERSION=""
RUN sh scripts/build-satelle-server.sh /satelle-server
RUN mkdir -p /rootfs && mkdir -m 1777 /rootfs/tmp

FROM scratch
# CA roots for outbound HTTPS to the OpenID Connect provider.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /satelle-server /satelle-server
COPY --from=build /rootfs/ /
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/satelle-server", "serve"]
CMD ["--behind-proxy", "--addr", "private:8080", "--metrics-addr", "private:9091"]
