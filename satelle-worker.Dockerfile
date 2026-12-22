FROM debian:bookworm-slim
RUN apt-get update \
	&& apt-get install --yes --no-install-recommends ca-certificates git procps tini xz-utils \
	&& rm -rf /var/lib/apt/lists/* /var/cache/apt /var/log/apt /var/log/dpkg.log \
	&& useradd --uid 10001 --user-group --create-home --shell /bin/bash satelle \
	&& git config --system user.name Satelle \
	&& git config --system user.email satelle@localhost \
	&& git config --system credential.helper '!f() { test "$1" = get && test -n "$SATELLE_GIT_TOKEN" || return 0; protocol= host=; while IFS== read -r name value; do case "$name" in protocol) protocol=$value;; host) host=$value;; esac; done; case "$protocol $SATELLE_FACTORY_URL" in "https https://$host/"*) printf "username=x-access-token\npassword=%s\n" "$SATELLE_GIT_TOKEN";; esac; }; f'
ARG COMMIT=""
ARG VERSION=""
LABEL org.opencontainers.image.revision="$COMMIT" org.opencontainers.image.version="$VERSION"
USER 10001:10001
COPY --chown=10001:10001 --chmod=0755 satelle-linux-amd64 /home/satelle/.local/bin/satelle
ENV HOME=/home/satelle PATH=/home/satelle/.local/bin:/usr/local/bin:/usr/bin:/bin SATELLE_FACTORY=/home/satelle/work/factory
WORKDIR /home/satelle
ENTRYPOINT ["/usr/bin/tini", "--", "/home/satelle/.local/bin/satelle", "worker", "--start"]
