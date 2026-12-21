#!/bin/sh
. "$(dirname -- "$0")/lib.sh"
start publish "$@"

need_tool gh "checking the tools" "$BOTH"
GH_REPO=${GH_REPO:-orbelle/satelle-2}
export GH_REPO
require_built
TAG=$(built_value tag)
[ -n "$TAG" ] || refuse "reading the build" "$BOTH" "$DIR/built names no tag"
[ -f "$DIR/assets/SHA256SUMS" ] || refuse "reading the build" "$BOTH" "$DIR/assets/SHA256SUMS is missing"
scratch
(cd "$DIR/assets" && sha256sum -c SHA256SUMS) >"$SCRATCH/sums.log" 2>&1 ||
	fail "checking SHA256SUMS" "$BOTH" "$(last_line "$SCRATCH/sums.log")"
[ -f "$DIR/images/$RECORD" ] || refuse "reading the build" "$BOTH" "$DIR/images/$RECORD is missing"
grep -q "\"commit\": \"$COMMIT\"" "$DIR/images/$RECORD" || refuse "reading the build" "$BOTH" "$DIR/images/$RECORD does not name $COMMIT"
set --
for pair in "server $SERVER_APP" "site $SITE_APP"; do
	kind=${pair% *}
	app=${pair#* }
	name=$(built_value "${kind}_archive")
	want=$(built_value "${kind}_sha256")
	[ -n "$name" ] && [ -n "$want" ] || refuse "reading the build" "$app" "$DIR/built names no $kind archive"
	[ -f "$DIR/images/$name" ] || refuse "checking the $kind archive" "$app" "$DIR/images/$name is missing"
	got=$(sha256_of "$DIR/images/$name")
	[ "$got" = "$want" ] || refuse "checking the $kind archive" "$app" "$name has sha256 $got, not the built $want"
	grep -q "\"archive\": \"$name\", \"sha256\": \"$want\"" "$DIR/images/$RECORD" || refuse "checking the $kind archive" "$app" "$RECORD does not name $name with sha256 $want"
	set -- "$@" "$DIR/images/$name"
done

if gh release view "$TAG" --json tagName >/dev/null 2>&1; then
	refuse "publishing $TAG" "$BOTH" "release $TAG already exists in $GH_REPO"
fi
latest=$(gh release view --json tagName --jq .tagName 2>/dev/null || true)
mark=--latest
if [ -n "$latest" ] && [ "$(printf '%s\n%s\n' "$latest" "$TAG" | sort -V | tail -n 1)" != "$TAG" ]; then
	mark=--latest=false
fi
version=${TAG#v}
notes="Satelle 2 $version, commit $COMMIT.

Install (Linux or macOS; verifies the download against SHA256SUMS; a Satelle 1.x \`satelle\` on PATH is left alone and this installs as \`satelle-2\` beside it):

\`\`\`
curl -fsSL https://github.com/$GH_REPO/releases/latest/download/install.sh | sh
\`\`\`

The server and site images are attached as OCI archives, and $RECORD names the commit, the version and each archive's sha256.

Update an installed release: \`satelle update\`. Pin this release: \`satelle update --to $version\` or \`curl -fsSL https://github.com/$GH_REPO/releases/download/$TAG/install.sh | SATELLE_VERSION=$version sh\`"
say "publishing $TAG at $COMMIT to $GH_REPO"
gh release create "$TAG" --target "$COMMIT" "$mark" --title "Satelle $TAG" --notes "$notes" "$DIR"/assets/* "$@" "$DIR/images/$RECORD" >"$SCRATCH/gh.log" 2>&1 ||
	fail "publishing $TAG" "$BOTH" "$(last_line "$SCRATCH/gh.log")"
printf 'tag=%s\n' "$TAG" >"$DIR/published"
say "published $TAG at $COMMIT"
