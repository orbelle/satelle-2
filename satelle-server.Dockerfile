# satelle-server image (SPEC 17.3): the satelle.dev server with sign-in. The
# Release workflow builds the hosted image from this file at each release
# commit and deploys it to satelle-2-server before it publishes. The root
# Dockerfile (satelle-hub) is separate.
FROM ghcr.io/orbelle/golang:1.25-bookworm@sha256:3b4a11519ad929d1e1d261a12cff056f0c85b735253d7d861346b9c6f8b36437 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG COMMIT=""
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
CMD ["--behind-proxy", "--addr", "private:8080"]
