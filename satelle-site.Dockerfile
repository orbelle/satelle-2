FROM ghcr.io/orbelle/golang:1.25-bookworm@sha256:3b4a11519ad929d1e1d261a12cff056f0c85b735253d7d861346b9c6f8b36437 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG COMMIT=""
RUN sh scripts/build-satelle-site.sh /satelle-site

FROM scratch
COPY --from=build /satelle-site /satelle-site
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/satelle-site", "serve"]
CMD ["--addr", "0.0.0.0:8080"]
