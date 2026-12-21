#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start build "$@"

need_tool git "checking the tools" "$BOTH"
need_tool go "checking the tools" "$BOTH"
need_tool docker "checking the tools" "$BOTH"
need_tool jq "checking the tools" "$BOTH"
need_tool tar "checking the tools" "$BOTH"
need_tool sha256sum "checking the tools" "$BOTH"
need_tool systemd-run "checking the tools" "$BOTH"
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

mkdir -p "$DIR"
say "running the cost gate at $COMMIT under 6.25% of one core"
sh "$SRC/scripts/cost-gate.sh" >"$DIR/cost-gate.log" 2>&1 ||
	fail "running the cost gate" "$SERVER_APP" "$(last_line "$DIR/cost-gate.log")"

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
for pair in "server $SERVER_APP" "site $SITE_APP"; do
	kind=${pair% *}
	app=${pair#* }
	ref=$REGISTRY/$app:$COMMIT
	file=$app-$COMMIT.oci.tar
	say "saving $ref as $file"
	docker save -o "$SCRATCH/$file" "$ref" >"$SCRATCH/$kind-save.log" 2>&1 ||
		fail "saving the $kind image" "$app" "$(last_line "$SCRATCH/$kind-save.log")"
	tar -tf "$SCRATCH/$file" >"$SCRATCH/$kind-layout.log" 2>&1 ||
		fail "saving the $kind image" "$app" "$(last_line "$SCRATCH/$kind-layout.log")"
	grep -qx 'oci-layout' "$SCRATCH/$kind-layout.log" && grep -qx 'index.json' "$SCRATCH/$kind-layout.log" ||
		fail "saving the $kind image" "$app" "$file is not an OCI image layout archive"
	sum=$(sha256sum "$SCRATCH/$file" | awk '{ print $1 }')
	printf '%s\n' "$sum" | grep -Eqx '[0-9a-f]{64}' || fail "saving the $kind image" "$app" "sha256sum gave no sha256 of $file"
	eval "${kind}_archive=\$file"
	eval "${kind}_sha256=\$sum"
done

printf '%s\n' "$CLI" | jq -R . | jq -s \
	--arg commit "$COMMIT" --arg version "v$VERSION" \
	--arg server_app "$SERVER_APP" --arg server_url "$SERVER_URL" --arg server_image "$REGISTRY/$SERVER_APP" --arg server_digest "$server_digest" --arg server_archive "$server_archive" --arg server_sha256 "$server_sha256" \
	--arg site_app "$SITE_APP" --arg site_url "$SITE_URL" --arg site_image "$REGISTRY/$SITE_APP" --arg site_digest "$site_digest" --arg site_archive "$site_archive" --arg site_sha256 "$site_sha256" \
	'{commit: $commit, version: $version, cli: ., images: [
		{kind: "server", app: $server_app, url: $server_url, image: $server_image, digest: $server_digest, archive: $server_archive, sha256: $server_sha256},
		{kind: "site", app: $site_app, url: $site_url, image: $site_image, digest: $site_digest, archive: $site_archive, sha256: $site_sha256}]}' >"$SCRATCH/$RECORD" ||
	fail "writing the release record" "$BOTH" "jq could not write $RECORD"
mv "$SCRATCH/$server_archive" "$SCRATCH/$site_archive" "$DIR/"
mv "$SCRATCH/$RECORD" "$DIR/$RECORD"
say "built v$VERSION at $COMMIT: $DIR/$RECORD"
