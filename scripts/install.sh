#!/bin/sh
# Install Satelle 2 from a published release (docs/RUN.md, Install a release):
#
#   curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh
#
# It downloads the binary for this host's OS and architecture, verifies it
# against the release's SHA256SUMS, installs it and prints what it installed.
# A Satelle 1.x "satelle" on PATH is never touched: Satelle 2 then goes beside
# it as "satelle-2". Otherwise it installs (or replaces) "satelle", keeping a
# replaced file as "<name>.prev". The release's upgrade guard
# (satelle-upgrade-guard-<os>-<arch>, verified the same way) goes beside it as
# satelle-upgrade-guard, keeping a replaced guard as satelle-upgrade-guard.prev,
# so satelle service install writes a guarded unit.
#
# Environment, set in front of sh:
#   SATELLE_VERSION       a release to install (2.2.0 or v2.2.0); default latest
#   SATELLE_INSTALL_NAME  the file name to install as
#   SATELLE_INSTALL_DIR   the directory to install into
#   SATELLE_RELEASE_BASE  where releases live (default the GitHub releases of
#                         orbelle/satelle-2; a mirror or a test fixture)
set -eu

say() { echo "satelle-2 install: $*"; }
die() { echo "satelle-2 install: $*" >&2; exit 1; }

base="${SATELLE_RELEASE_BASE:-https://github.com/orbelle/satelle-2/releases}"

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$os" in
	linux | darwin) ;;
	*) die "unsupported OS '$os': releases ship Linux and macOS binaries only; nothing installed" ;;
esac
case "$arch" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "unsupported architecture '$arch': releases ship amd64 and arm64 only; nothing installed" ;;
esac

if [ -n "${SATELLE_VERSION:-}" ]; then
	version=${SATELLE_VERSION#v}
	case "$version" in
		"" | *[!0-9.]* | .* | *. | *..*) die "SATELLE_VERSION '$SATELLE_VERSION' is not X.Y.Z" ;;
	esac
	url="$base/download/v$version"
	what="v$version"
else
	url="$base/latest/download"
	what="the latest release"
fi

fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$1" -o "$2"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "needs curl or wget to download; nothing installed"
	fi
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	else
		die "needs sha256sum or shasum to verify the download; nothing installed"
	fi
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

asset="satelle-$os-$arch"
say "downloading $asset from $what ($url)"
fetch "$url/SHA256SUMS" "$tmp/SHA256SUMS" || die "could not download SHA256SUMS from $url; nothing installed"
fetch "$url/$asset" "$tmp/$asset" || die "could not download $asset from $url; nothing installed"

want=$(awk -v a="$asset" '$2 == a || $2 == "*" a { print $1; exit }' "$tmp/SHA256SUMS")
[ -n "$want" ] || die "SHA256SUMS has no entry for $asset; nothing installed"
got=$(sha256 "$tmp/$asset")
[ "$want" = "$got" ] || die "checksum mismatch for $asset (SHA256SUMS $want, downloaded $got); nothing installed"
say "verified $asset against SHA256SUMS ($got)"

guard_asset="satelle-upgrade-guard-$os-$arch"
guard_want=$(awk -v a="$guard_asset" '$2 == a || $2 == "*" a { print $1; exit }' "$tmp/SHA256SUMS")
if [ -n "$guard_want" ]; then
	fetch "$url/$guard_asset" "$tmp/$guard_asset" || die "could not download $guard_asset from $url; nothing installed"
	guard_got=$(sha256 "$tmp/$guard_asset")
	[ "$guard_want" = "$guard_got" ] || die "checksum mismatch for $guard_asset (SHA256SUMS $guard_want, downloaded $guard_got); nothing installed"
	say "verified $guard_asset against SHA256SUMS ($guard_got)"
fi

chmod 0755 "$tmp/$asset"
line=$("$tmp/$asset" version 2>/dev/null | head -n 1) || line=
case "$line" in
	"satelle 2."*) ;;
	*) die "the downloaded binary does not run as Satelle 2 here (${line:-no version}); nothing installed" ;;
esac

# The satelle already on PATH decides the default name and directory: a 1.x
# (or one that does not say it is 2.x) is left alone and Satelle 2 goes beside
# it as satelle-2; a 2.x is replaced where it is.
existing=$(command -v satelle 2>/dev/null || true)
case "$existing" in /*) ;; *) existing= ;; esac
existing_line=
existing_v2=
if [ -n "$existing" ]; then
	existing_line=$("$existing" version 2>/dev/null | head -n 1) || existing_line=
	case "$existing_line" in "satelle 2."*) existing_v2=1 ;; esac
fi
if [ -n "$existing" ] && [ -z "$existing_v2" ]; then
	name=satelle-2
else
	name=satelle
fi
if [ -n "$existing" ]; then
	dir=$(dirname "$existing")
else
	dir="$HOME/.local/bin"
fi
name="${SATELLE_INSTALL_NAME:-$name}"
dir="${SATELLE_INSTALL_DIR:-$dir}"
case "$name" in
	"" | */*) die "SATELLE_INSTALL_NAME '$name' must be a file name" ;;
esac

target="$dir/$name"
mkdir -p "$dir" || die "cannot create $dir; set SATELLE_INSTALL_DIR to a directory you can write; nothing installed"
staged="$dir/.$name.new.$$"
cp "$tmp/$asset" "$staged" 2>/dev/null || die "cannot write to $dir; set SATELLE_INSTALL_DIR to a directory you can write; nothing installed"
chmod 0755 "$staged"
prev=
if [ -e "$target" ]; then
	mv -f "$target" "$target.prev" || { rm -f "$staged"; die "cannot keep $target as $target.prev; nothing installed"; }
	prev="$target.prev"
fi
mv -f "$staged" "$target"

guard="$dir/satelle-upgrade-guard"
if [ -n "$guard_want" ]; then
	staged_guard="$dir/.satelle-upgrade-guard.new.$$"
	if cp "$tmp/$guard_asset" "$staged_guard" 2>/dev/null && chmod 0755 "$staged_guard"; then
		if [ -e "$guard" ]; then
			mv -f "$guard" "$guard.prev"
		else
			rm -f "$guard.prev"
		fi
		mv -f "$staged_guard" "$guard"
		say "installed the upgrade guard $guard"
	else
		rm -f "$staged_guard"
		say "could not install the upgrade guard $guard: satelle service install warns that rollback is best effort until it stands there"
	fi
else
	say "this release lists no $guard_asset: the upgrade guard beside $target is unchanged"
fi

installed=$("$target" version 2>/dev/null | head -n 1) || installed=
say "installed $target"
say "$installed"
if [ -n "$prev" ]; then
	say "kept the replaced file as $prev"
fi
if [ -n "$existing" ] && [ -z "$existing_v2" ] && [ "$existing" != "$target" ]; then
	say "left $existing untouched (${existing_line:-it printed no version}); Satelle 2 is installed beside it as $name"
fi
if [ "$name" != satelle ]; then
	say "use Satelle 2 with: $name (for example: $name help start)"
fi
if [ -n "$existing" ] && [ -z "$existing_v2" ]; then
	say "next: $name migrate host --plan   lists what moving this host off Satelle 1.x changes; then $name migrate host makes satelle Satelle 2"
fi
case ":$PATH:" in
	*":$dir:"*) ;;
	*) say "$dir is not on PATH: add it (export PATH=\"$dir:\$PATH\") or run $target" ;;
esac
