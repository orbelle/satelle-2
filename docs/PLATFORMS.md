# Satelle on Linux and macOS

Use the archive matching the machine that will run the program. Each CLI ZIP
contains one executable, these instructions, the MIT licence and notices.

| Platform | Intel / AMD 64-bit | ARM 64-bit |
|---|---|---|
| Linux | `satelle-linux-amd64.zip` | `satelle-linux-arm64.zip` |
| macOS | `satelle-darwin-amd64.zip` | `satelle-darwin-arm64.zip` (Apple silicon) |

Compare the archive digest to `SHA256SUMS` using `sha256sum` on Linux or
`shasum -a 256` on macOS. These local builds are not developer-signed or
notarised. Place `satelle` in a trusted directory on `PATH`, outside all
checkouts, for example `~/.local/bin`.

Run `satelle init` at the root of a Git repository. Commit the generated
`.satelle/.gitignore` and `.satelle/satelle.toml`, not the local
`.satelle/runtime/` ledger. Commit `.claude/settings.json` and
`.pi/extensions/satelle-brief.js` too, in which `init` installs the brief for
sessions of Claude Code and of pi.

## Storage

Keep a factory on a single local filesystem supporting hard links, locking
and same-directory replacement, such as ext4 or APFS. Do not share the ledger
over a network drive or synchronise live copies. Avoid case-only aliases of
file names. Keep offline backups.

## Build and test from source

Use Go 1.25+ and Git. From the repository root:

```text
go build -trimpath -buildvcs=false -o bin/ ./cmd/satelle
go test -count=1 ./...
go run ./cmd/dist
```

The last command (`make dist`) cross-builds the four CLI ZIPs in `dist/`,
verifies the command, OS, architecture and disabled cgo in each binary's Go
metadata, and writes `dist/SHA256SUMS`. For self-hosting, see `docs/HOSTING.md`
in the source. Neither build uploads or publishes anything. The test account
must be able to create disposable symlinks; these checks are not skipped.
Cross-compilation alone is not native runtime validation.
