#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start build "$@"
build_dir
need git go docker jq tar sha256sum

if [ -f "$DIR/$RECORD" ]; then
	check_build
	say "$TAG at $COMMIT is already built: $DIR"
	exit 0
fi
[ ! -d "$DIR" ] || rmdir "$DIR" 2>/dev/null || refuse "checking the build directory" "$DIR holds files and no $RECORD"
git -C "$ROOT" cat-file -e "$COMMIT^{commit}" 2>/dev/null || refuse "checking the commit" "$COMMIT is not a commit of $ROOT"

SRC=$SCRATCH/src
git -C "$ROOT" worktree add --quiet --detach "$SRC" "$COMMIT" >"$SCRATCH/log" 2>&1 || fail "checking out $COMMIT" "$(reason "$SCRATCH/log")"
trap 'git -C "$ROOT" worktree remove --force "$SRC" >/dev/null 2>&1 || true; cleanup' EXIT

PART=$DIR.part
rm -rf "$PART"
mkdir -p "$PART"
say "building the program at $COMMIT"
TAG=$(cd "$SRC" && go run ./cmd/dist -release -branch "$BRANCH" -out "$PART" 2>"$SCRATCH/log") || fail "building the program" "$(reason "$SCRATCH/log")"

for kind in $KINDS; do
	image=satelle-2-$kind:$COMMIT
	archive=satelle-2-$kind-$COMMIT.oci.tar
	say "building $image at $TAG"
	BUILDX_NO_DEFAULT_ATTESTATIONS=1 docker build --platform linux/amd64 -f "$SRC/satelle-$kind.Dockerfile" \
		--build-arg COMMIT="$COMMIT" --build-arg VERSION="${TAG#v}" -t "$image" "$SRC" >"$SCRATCH/log" 2>&1 ||
		fail "building the $kind image" "$(reason "$SCRATCH/log")"
	docker save -o "$PART/$archive" "$image" >"$SCRATCH/log" 2>&1 || fail "saving the $kind image" "$(reason "$SCRATCH/log")"
	tar -tf "$PART/$archive" 2>/dev/null | grep -qx index.json || fail "saving the $kind image" "$archive is not an OCI archive"
	sum=$(sha256sum "$PART/$archive")
	jq -n --arg kind "$kind" --arg archive "$archive" --arg sha256 "${sum%% *}" '{kind: $kind, archive: $archive, sha256: $sha256}' >>"$SCRATCH/images"
done

schema=$(docker run --rm --platform linux/amd64 --entrypoint /satelle-hub "satelle-2-hub:$COMMIT" schema 2>"$SCRATCH/log") || fail "reading the schema that the images need" "$(reason "$SCRATCH/log")"
printf '%s\n' "$schema" | grep -Eqx '[1-9][0-9]*' || fail "reading the schema that the images need" "satelle-hub says '$schema'"

jq -s --argjson schema "$schema" --arg commit "$COMMIT" --arg version "$TAG" '{commit: $commit, version: $version, schema: $schema, images: .}' "$SCRATCH/images" >"$PART/$RECORD"
mv "$PART" "$DIR"
say "built $TAG at $COMMIT: $DIR"
