#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start build "$@"

need_tool git "checking the tools" "$BOTH"
need_tool go "checking the tools" "$BOTH"
need_tool docker "checking the tools" "$BOTH"
need_tool jq "checking the tools" "$BOTH"
[ -n "$REGISTRY" ] || refuse "checking the registry" "$BOTH" "RELEASE_REGISTRY is not set: name the registry the services are deployed from"
check_commit
if [ -f "$DIR/$RECORD" ]; then
	refuse "checking the build directory" "$BOTH" "$DIR/$RECORD exists: $COMMIT is built once"
fi

scratch
SRC=$SCRATCH/src
git -C "$ROOT" worktree add --quiet --detach "$SRC" "$COMMIT" >"$SCRATCH/log" 2>&1 ||
	fail "checking out $COMMIT" "$BOTH" "$(last_line "$SCRATCH/log")"
trap 'git -C "$ROOT" worktree remove --force "$SRC" >/dev/null 2>&1 || true; cleanup' EXIT

VERSION=$(cd "$SRC" && go run ./cmd/dist -version -main "$MAIN" 2>"$SCRATCH/version.log") ||
	fail "reading the version" "$BOTH" "$(last_line "$SCRATCH/version.log")"
case $VERSION in
*[!0-9.]* | '') refuse "reading the version" "$BOTH" "$COMMIT builds as $VERSION, not a release version of $MAIN" ;;
esac
CLI=$(cd "$SRC" && go run ./cmd/dist -assets 2>"$SCRATCH/assets.log") ||
	fail "reading the CLI assets" "$BOTH" "$(last_line "$SCRATCH/assets.log")"
[ -n "$CLI" ] || fail "reading the CLI assets" "$BOTH" "cmd/dist -assets named no asset"

for pair in "server $SERVER_APP" "site $SITE_APP"; do
	kind=${pair% *}
	app=${pair#* }
	ref=$REGISTRY/$app:$COMMIT
	say "building $ref at version $VERSION"
	docker build -f "$SRC/satelle-$kind.Dockerfile" --build-arg COMMIT="$COMMIT" --build-arg VERSION="$VERSION" -t "$ref" "$SRC" >"$SCRATCH/$kind-build.log" 2>&1 ||
		fail "building the $kind image" "$app" "$(last_line "$SCRATCH/$kind-build.log")"
	say "pushing $ref"
	docker push "$ref" >"$SCRATCH/$kind-push.log" 2>&1 ||
		fail "pushing the $kind image" "$app" "$(last_line "$SCRATCH/$kind-push.log")"
	digest=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$ref" 2>"$SCRATCH/$kind-inspect.log" | sed -n "s|^$REGISTRY/$app@\(sha256:[0-9a-f]\{64\}\)\$|\1|p" | head -n 1)
	[ -n "$digest" ] || fail "pushing the $kind image" "$app" "$ref has no digest in $REGISTRY"
	eval "${kind}_digest=\$digest"
done

mkdir -p "$DIR"
printf '%s\n' "$CLI" | jq -R . | jq -s \
	--arg commit "$COMMIT" --arg version "$VERSION" --arg tag "v$VERSION" \
	--arg server_app "$SERVER_APP" --arg server_url "$SERVER_URL" --arg server_image "$REGISTRY/$SERVER_APP" --arg server_digest "$server_digest" \
	--arg site_app "$SITE_APP" --arg site_url "$SITE_URL" --arg site_image "$REGISTRY/$SITE_APP" --arg site_digest "$site_digest" \
	'{commit: $commit, version: $version, tag: $tag, cli: ., services: [
		{app: $server_app, url: $server_url, image: $server_image, digest: $server_digest},
		{app: $site_app, url: $site_url, image: $site_image, digest: $site_digest}]}' >"$DIR/$RECORD.tmp" ||
	fail "writing the release record" "$BOTH" "jq could not write $DIR/$RECORD"
mv "$DIR/$RECORD.tmp" "$DIR/$RECORD"
say "built v$VERSION at $COMMIT: $DIR/$RECORD"
