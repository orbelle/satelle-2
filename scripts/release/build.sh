#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start build "$@"

need_tool git "checking the tools" "$BOTH"
need_tool go "checking the tools" "$BOTH"
need_tool docker "checking the tools" "$BOTH"
need_tool sha256sum "checking the tools" "$BOTH"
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
	eval "${kind}_id=\$id"
done

{
	printf 'commit=%s\n' "$COMMIT"
	printf 'tag=%s\n' "$TAG"
	printf 'commands=%s\n' "$COMMANDS"
	printf 'server_image=%s\n' "$(image "$SERVER_APP")"
	printf 'server_id=%s\n' "$server_id"
	printf 'site_image=%s\n' "$(image "$SITE_APP")"
	printf 'site_id=%s\n' "$site_id"
} >"$DIR/built.tmp"
mv "$DIR/built.tmp" "$DIR/built"
say "built $TAG at $COMMIT in $DIR"
