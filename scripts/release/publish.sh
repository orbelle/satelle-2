#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start publish "$@"
build_dir
need gh jq sha256sum
[ -f "$DIR/$RECORD" ] || refuse "reading $RECORD" "$DIR/$RECORD is missing: run scripts/release/build.sh $COMMIT first"
check_build

view() {
	gh release view "$TAG" --json isDraft,targetCommitish,assets 2>"$SCRATCH/view" && return
	grep -qi 'release not found' "$SCRATCH/view" && return
	cat "$SCRATCH/view" >&2
	return 1
}

ensure() {
	view >"$SCRATCH/found" || return 1
	[ -s "$SCRATCH/found" ] || gh release create "$TAG" --draft --target "$COMMIT" --title "Satelle $TAG" --notes "$NOTES"
}

present() {
	view >"$SCRATCH/release" || return 1
	[ -s "$SCRATCH/release" ] || {
		echo "$GH_REPO does not hold it" >&2
		return 1
	}
}

uploaded() { jq -r --arg name "$1" '.assets[] | select(.name == $name) | .digest // "without a digest"' "$SCRATCH/release"; }

complete() {
	present || return 1
	while read -r sum name; do
		has=$(uploaded "$name")
		[ "$has" = "sha256:$sum" ] || {
			echo "$name is ${has:-missing}, not sha256:$sum" >&2
			return 1
		}
	done <"$SCRATCH/sums"
}

NOTES="Satelle 2 ${TAG#v}, commit $COMMIT.

Install (Linux or macOS; verifies the download against SHA256SUMS; a Satelle 1.x \`satelle\` on PATH is left alone and this installs as \`satelle-2\` beside it):

\`\`\`
curl -fsSL https://github.com/$GH_REPO/releases/latest/download/install.sh | sh
\`\`\`"

try "reading the tag $TAG" gh api "repos/$GH_REPO/git/matching-refs/tags/$TAG" --jq ".[] | select(.ref == \"refs/tags/$TAG\") | .object.type + \" \" + .object.sha"
tagged=$(cat "$SCRATCH/out")
case $tagged in
"tag "*)
	try "reading the tag $TAG" gh api "repos/$GH_REPO/git/tags/${tagged#* }" --jq .object.sha
	tagged=$(cat "$SCRATCH/out")
	;;
esac
tagged=${tagged#* }
[ -z "$tagged" ] || [ "$tagged" = "$COMMIT" ] || refuse "publishing $TAG" "the tag is at $tagged, not at $COMMIT"

try "creating the release $TAG" ensure
try "reading the release $TAG" present
draft=$(jq -r .isDraft "$SCRATCH/release")
if [ "$draft" = true ]; then
	target=$(jq -r .targetCommitish "$SCRATCH/release")
	[ "$target" = "$COMMIT" ] || refuse "publishing $TAG" "a draft of it is at $target, not at $COMMIT"
fi

while read -r sum name; do
	has=$(uploaded "$name")
	[ "$has" != "sha256:$sum" ] || continue
	[ -z "$has" ] || [ "$draft" = true ] || refuse "publishing $TAG" "$name is published as $has, not sha256:$sum"
	say "uploading $name"
	try "uploading $name to $TAG" gh release upload "$TAG" "$DIR/$name" --clobber
done <"$SCRATCH/sums"

try "checking the files of $TAG" complete
[ "$draft" = false ] || try "publishing $TAG" gh release edit "$TAG" --draft=false --latest
say "published $TAG at $COMMIT: https://github.com/$GH_REPO/releases/tag/$TAG"
