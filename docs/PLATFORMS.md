# Satelle on Linux, macOS and Windows

Use the archive matching the machine that will execute the CLI. Each CLI ZIP
contains one executable, these instructions, the MIT licence and notices.
Workers do not need the optional server. Server archives and checksums
are built separately; a CLI release never upgrades a running authority.

| Platform | Intel / AMD 64-bit | ARM 64-bit |
|---|---|---|
| Linux | `satelle-linux-amd64.zip` | `satelle-linux-arm64.zip` |
| macOS | `satelle-darwin-amd64.zip` | `satelle-darwin-arm64.zip` (Apple silicon) |
| Windows | `satelle-windows-amd64.zip` | `satelle-windows-arm64.zip` |

Compare the archive digest to `SHA256SUMS` using `sha256sum` on Linux,
`shasum -a 256` on macOS or `Get-FileHash` in PowerShell. These local builds
are not developer-signed or notarised. Follow your organisation's software
distribution policy. Extract into a new directory alongside any older tools.
No shell integration or agent configuration is required. A factory host
keeps each factory's `satelle serve` running as a user service: on Linux,
`satelle service install` in the factory's control checkout (see
[Keep a factory's serve running](RUN.md#keep-a-factorys-serve-running-linux)).
macOS and Windows have no service command yet; run `satelle serve` there by hand.

## Install once per host

Place `satelle` (Windows: `satelle.exe`) in a trusted directory on `PATH`,
outside all checkouts. For example, use `~/.local/bin` on Linux or macOS,
or a user tools directory on Windows. From a trusted source checkout,
`go install ./cmd/satelle` installs to `GOBIN` or Go's default binary
directory. Do not overwrite an existing 1.x installation during evaluation.

Run `satelle init` at a new repository or factory root. Commit the generated
`.satelle/.gitignore` and your own `.satelle/factory.json`, not the local
`.satelle/runtime/` ledger or executable. See `docs/COMMISSION.md` in the
source for commissioning and using a shared authority from a clone.

## Try a blank installation

Run from the extracted directory. These examples initialise only a new,
disposable authority directory. No workflows or identities are supplied.

Linux / macOS:

```sh
root=$(mktemp -d)
root=$(cd "$root" && pwd -P)
./satelle -dir "$root/state" init
./satelle -dir "$root/state" report
```

Windows PowerShell:

```powershell
$root = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $root 'state'
.\satelle.exe -dir $state init
.\satelle.exe -dir $state report
```

Expect `{"Blank":true,"Sequence":0}`. Only if a host requires it, `install-hook`
creates a native copy named `pre-action` (`pre-action.exe` on Windows) inside
the state directory. It never registers itself. The trusted host sets
`SATELLE_ACTOR` and supplies a single JSON event on stdin. No Bash or
PowerShell runtime is needed for the hook. When updating, retire the old
hook copy while workers are stopped and install the matching new one.
See `docs/COMMISSION.md` in the source for workflow and authority examples.

## Storage and interoperability

Keep the authority and forge on a single local filesystem supporting hard
links, locking and same-directory replacement, such as ext4, APFS or NTFS.
Use private host directories and user-only ACLs on Windows. Do not share
the ledger over a network drive or synchronise live copies. Other machines
use the server API over HTTPS, regardless of OS. Only the authority host
needs to understand its absolute forge and test-runner paths.

Unix writers use `flock` and directory sync. Windows writers use `LockFileEx`,
flushed temporary files and same-directory replacement (write-through where
available). Windows has no equivalent directory sync for link or removal
metadata. Keep matched offline backups. Forge paths must be real absolute
directories, not symlink aliases. Use canonical paths on macOS. In JSON use
escaped backslashes for native Windows paths, e.g. `C:\\Factory\\forge`.
Revision and archive paths use `/` on all platforms. Avoid case-only aliases
and platform-reserved names. Specify native executable paths, including
`.exe`, for station adapters and test runners.

## Build and test from source

Use Go 1.25+ and Git. From the repository root, on any of the three hosts:

```text
go build -trimpath -buildvcs=false -o bin/ ./cmd/satelle
go test -count=1 ./...
go run ./cmd/check-goals
go run ./cmd/dist
```

The last command (`make dist`) cross-builds all six CLI ZIPs in `dist/`,
verifies the command, OS, architecture and disabled cgo in each binary's Go
metadata, and writes `dist/SHA256SUMS`. For self-hosting, see `docs/SERVER.md`
in the source. Neither build uploads or publishes anything. The platform
workflow runs tests on Linux only until the Linux version is settled; macOS and Windows return in a later platform story. The test account
must be able to create disposable symlinks; these checks are not skipped.
Cross-compilation alone is not native runtime validation.
