#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start build "$@"
build_dir
need git go jq tar sha256sum xz gpgv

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

say "building the images at $TAG"
mkdir "$SCRATCH/programs"
cp "$PART/satelle-linux-amd64" "$SCRATCH/programs/satelle"
for kind in $KINDS; do
	(cd "$SRC" && GOOS=linux GOARCH=amd64 VERSION="${TAG#v}" COMMIT="$COMMIT" sh "$SRC/scripts/build-satelle-$kind.sh" "$SCRATCH/programs/satelle-$kind") >"$SCRATCH/log" 2>&1 ||
		fail "building satelle-$kind" "$(reason "$SCRATCH/log")"
done
(cd "$SRC" && go run ./cmd/images -programs "$SCRATCH/programs" -commit "$COMMIT" -version "${TAG#v}" \
	-created "$(git show -s --format=%cI "$COMMIT")" -arch amd64 -out "$PART" $IMAGES) >"$SCRATCH/log" 2>&1 ||
	fail "building the images" "$(reason "$SCRATCH/log")"
for kind in $IMAGES; do
	archive=satelle-2-$kind-$COMMIT.oci.tar
	digest=$(tar -xOf "$PART/$archive" index.json 2>/dev/null | jq -r '.manifests[0].digest' 2>/dev/null) || digest=''
	printf '%s\n' "$digest" | grep -Eqx 'sha256:[0-9a-f]{64}' || fail "reading the $kind image" "$archive is not an OCI archive that names a digest"
	sum=$(sha256sum "$PART/$archive")
	jq -n --arg kind "$kind" --arg archive "$archive" --arg sha256 "${sum%% *}" --arg digest "$digest" \
		'{kind: $kind, archive: $archive, sha256: $sha256, digest: $digest}' >>"$SCRATCH/images"
done

state=$("$PART/satelle-$(go env GOOS)-$(go env GOARCH)" version --state 2>"$SCRATCH/log") || state=''
jq -s --arg commit "$COMMIT" --arg version "$TAG" --arg state "$state" '{commit: $commit, version: $version, state: $state, images: .}' "$SCRATCH/images" >"$PART/$RECORD"
mv "$PART" "$DIR"
say "built $TAG at $COMMIT: $DIR"
