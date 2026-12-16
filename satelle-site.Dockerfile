# satelle-site image (SPEC 17.1, 17.4.2): the public site, stateless, with its
# own release identity (tag satelle-site/vX.Y.Z, stamped from
# satelle-site.version in .version). It holds no secret and makes no outbound
# call, so the final image carries no CA roots. The hosted image is built and
# pinned by satelle-2-infra (story web-01b); this repository builds and pushes
# no image.
FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN v="$(sed -n 's/^satelle-site\.version:[[:space:]]*//p' .version)" && \
    test -n "$v" && \
    CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.Version=${v}" -o /satelle-site ./cmd/satelle-site

FROM scratch
COPY --from=build /satelle-site /satelle-site
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/satelle-site", "serve"]
CMD ["--addr", "0.0.0.0:8080"]
