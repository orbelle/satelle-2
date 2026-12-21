#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start build "$@"

need_tool git "checking the tools" "$BOTH"
need_tool go "checking the tools" "$BOTH"
need_tool docker "checking the tools" "$BOTH"
need_tool sha256sum "checking the tools" "$BOTH"
need_tool tar "checking the tools" "$BOTH"
need_tool systemd-run "checking the tools" "$BOTH"
git -C "$ROOT" cat-file -e "$COMMIT^{commit}" 2>/dev/null || refuse "checking the commit" "$BOTH" "$COMMIT is not a commit of $ROOT"
git -C "$ROOT" rev-parse -q --verify "$MAIN^{commit}" >/dev/null || refuse "checking the commit" "$BOTH" "$MAIN is not a ref of $ROOT"
git -C "$ROOT" merge-base --is-ancestor "$COMMIT" "$MAIN" || refuse "checking the commit" "$BOTH" "$COMMIT is not a commit of $MAIN"
if [ -f "$DIR/built" ]; then
	refuse "checking the build directory" "$BOTH" "$DIR/built exists: $COMMIT is built once"
fi

scratch
rm -rf "$DIR"
mkdir -p "$DIR"
SRC=$SCRATCH/src
git -C "$ROOT" worktree add --quiet --detach "$SRC" "$COMMIT" >"$SCRATCH/log" 2>&1 ||
	fail "checking out $COMMIT" "$BOTH" "$(last_line "$SCRATCH/log")"
trap 'git -C "$ROOT" worktree remove --force "$SRC" >/dev/null 2>&1 || true; cleanup' EXIT

say "running the cost gate at $COMMIT under 6.25% of one core"
sh "$SRC/scripts/cost-gate.sh" >"$DIR/cost-gate.log" 2>&1 ||
	fail "running the cost gate" "$SERVER_APP" "$(last_line "$DIR/cost-gate.log")"

say "building the binaries and SHA256SUMS at $COMMIT"
(cd "$SRC" && go run ./cmd/dist -release -main "$MAIN" -out "$DIR/assets") >"$DIR/tag" 2>"$DIR/dist.log" ||
	fail "building the binaries" "$BOTH" "$(last_line "$DIR/dist.log")"
TAG=$(last_line "$DIR/tag")
case $TAG in
v[0-9]*) ;;
*) fail "building the binaries" "$BOTH" "cmd/dist printed no release tag" ;;
esac
(cd "$DIR/assets" && sha256sum -c SHA256SUMS) >"$DIR/sums.log" 2>&1 ||
	fail "checking SHA256SUMS" "$BOTH" "$(last_line "$DIR/sums.log")"
COMMANDS=$(cd "$SRC" && go run ./cmd/dist -commands 2>"$DIR/commands.log") ||
	fail "reading the hub command set" "$SERVER_APP" "$(last_line "$DIR/commands.log")"

for pair in "server $SERVER_APP" "site $SITE_APP"; do
	kind=${pair% *}
	app=${pair#* }
	say "building $(image "$app")"
	docker build -f "$SRC/satelle-$kind.Dockerfile" --build-arg COMMIT="$COMMIT" --build-arg VERSION="${TAG#v}" -t "$(image "$app")" "$SRC" >"$DIR/$kind-build.log" 2>&1 ||
		fail "building the $kind image" "$app" "$(last_line "$DIR/$kind-build.log")"
	id=$(docker image inspect --format '{{.Id}}' "$(image "$app")" 2>"$DIR/$kind-inspect.log") ||
		fail "building the $kind image" "$app" "$(last_line "$DIR/$kind-inspect.log")"
	case $id in
	sha256:*) ;;
	*) fail "building the $kind image" "$app" "docker image inspect named no sha256 image id" ;;
	esac
	eval "${kind}_id=\$id"
done

mkdir -p "$DIR/images"
for pair in "server $SERVER_APP" "site $SITE_APP"; do
	kind=${pair% *}
	app=${pair#* }
	say "saving $(image "$app") as $(archive "$app")"
	docker save -o "$DIR/images/$(archive "$app")" "$(image "$app")" >"$DIR/$kind-save.log" 2>&1 ||
		fail "saving the $kind image" "$app" "$(last_line "$DIR/$kind-save.log")"
	tar -tf "$DIR/images/$(archive "$app")" >"$DIR/$kind-layout.log" 2>&1 ||
		fail "saving the $kind image" "$app" "$(last_line "$DIR/$kind-layout.log")"
	grep -qx 'oci-layout' "$DIR/$kind-layout.log" && grep -qx 'index.json' "$DIR/$kind-layout.log" ||
		fail "saving the $kind image" "$app" "$(archive "$app") is not an OCI image layout archive"
	sum=$(sha256_of "$DIR/images/$(archive "$app")")
	eval "${kind}_sha256=\$sum"
done

{
	printf '{\n'
	printf '  "commit": "%s",\n' "$COMMIT"
	printf '  "version": "%s",\n' "$TAG"
	printf '  "images": [\n'
	printf '    {"kind": "server", "app": "%s", "image": "%s", "archive": "%s", "sha256": "%s", "id": "%s"},\n' "$SERVER_APP" "$(image "$SERVER_APP")" "$(archive "$SERVER_APP")" "$server_sha256" "$server_id"
	printf '    {"kind": "site", "app": "%s", "image": "%s", "archive": "%s", "sha256": "%s", "id": "%s"}\n' "$SITE_APP" "$(image "$SITE_APP")" "$(archive "$SITE_APP")" "$site_sha256" "$site_id"
	printf '  ]\n'
	printf '}\n'
} >"$DIR/images/$RECORD"

{
	printf 'commit=%s\n' "$COMMIT"
	printf 'tag=%s\n' "$TAG"
	printf 'commands=%s\n' "$COMMANDS"
	printf 'server_image=%s\n' "$(image "$SERVER_APP")"
	printf 'server_id=%s\n' "$server_id"
	printf 'server_archive=%s\n' "$(archive "$SERVER_APP")"
	printf 'server_sha256=%s\n' "$server_sha256"
	printf 'site_image=%s\n' "$(image "$SITE_APP")"
	printf 'site_id=%s\n' "$site_id"
	printf 'site_archive=%s\n' "$(archive "$SITE_APP")"
	printf 'site_sha256=%s\n' "$site_sha256"
} >"$DIR/built.tmp"
mv "$DIR/built.tmp" "$DIR/built"
say "built $TAG at $COMMIT in $DIR"
