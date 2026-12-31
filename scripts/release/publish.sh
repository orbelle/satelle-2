#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start publish "$@"
build_dir
need curl gh jq sha256sum
LIMIT=${RELEASE_IMAGE_SECONDS:-1800}
POLL=${RELEASE_POLL_SECONDS:-15}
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

pushed() {
	try "reading the runs of worker.yml" gh run list --workflow worker.yml --event workflow_dispatch --limit 50 --json databaseId,status,conclusion,url,displayTitle \
		--jq "[.[] | select(.displayTitle == \"worker $TAG $sum\")] | max_by(.databaseId) // empty | \"\(.databaseId) \(.status) \(.url) \(.conclusion)\""
	read -r id state url conclusion <"$SCRATCH/out" || true
}

push() {
	sum=$(jq -r '.images[] | select(.kind == "worker") | .sha256' "$DIR/$RECORD")
	pushed
	seen=0
	if [ -z "$id" ] || { [ "$state" = completed ] && [ "$conclusion" != success ]; }; then
		seen=${id:-0}
		say "pushing $WORKER_IMAGE:$TAG"
		try "starting worker.yml" gh workflow run worker.yml --ref "$BRANCH" -f commit="$COMMIT" -f tag="$TAG" -f sha256="$sum"
		pushed
	fi
	waited=0
	while [ "${id:-0}" -le "$seen" ] || [ "$state" != completed ]; do
		[ "$waited" -lt "$LIMIT" ] || {
			[ "${id:-0}" -gt "$seen" ] || fail "waiting for the run of worker.yml" "none began for $TAG in $waited seconds"
			fail "waiting for the run of worker.yml" "it is $state after $waited seconds: $url"
		}
		waited=$((waited + POLL))
		sleep "$POLL"
		pushed
	done
	[ "$conclusion" = success ] || fail "pushing $WORKER_IMAGE:$TAG" "the run ended as $conclusion: $url"
	curl -q -fsS --max-time 10 "https://ghcr.io/token?service=ghcr.io&scope=repository:${WORKER_IMAGE#*/}:pull" >/dev/null 2>"$SCRATCH/err" ||
		say "$WORKER_IMAGE cannot be pulled without a sign-in ($(reason "$SCRATCH/err")). An admin of ${GH_REPO%/*} can make it public: https://github.com/orgs/${GH_REPO%/*}/packages/container/${WORKER_IMAGE##*/}/settings"
}

anew() {
	mine=$(jq -r '.state // empty' "$DIR/$RECORD")
	[ -n "$mine" ] || return 0
	(try "reading $RECORD of the release before" gh release download --pattern "$RECORD" --output "$SCRATCH/before" --clobber) || return 0
	before=$(jq -r '.state // empty' "$SCRATCH/before" 2>/dev/null) || return 0
	[ "$mine" != "$before" ]
}

NOTES="Satelle 2 ${TAG#v}, commit $COMMIT.

Install (Linux or macOS; verifies the download against SHA256SUMS; a Satelle 1.x \`satelle\` on PATH is left alone and this installs as \`satelle-2\` beside it):

\`\`\`
curl -fsSL https://github.com/$GH_REPO/releases/latest/download/install.sh | sh
\`\`\`

The token that the server gives a machine for git can also approve a pull request that somebody else pushed. Where a person is meant to approve, the rule of the branch has to require a review from code owners, with a CODEOWNERS file on that branch that names people for every file, and to dismiss approvals when new commits are pushed."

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
if [ "$draft" = true ]; then
	push
	if anew; then
		NOTES="$NOTES

Once after the update each machine makes its state anew, from its whole ledger. This takes time and memory."
		say "the notes of $TAG say that each machine makes its state anew"
	fi
	try "publishing $TAG" gh release edit "$TAG" --draft=false --latest --notes "$NOTES"
fi
say "published $TAG at $COMMIT: https://github.com/$GH_REPO/releases/tag/$TAG"
