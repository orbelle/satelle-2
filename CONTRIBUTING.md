# Entries: where a new one goes

Stories land in parallel. When two of them append to the same list in the same
file, the second one to merge conflicts and goes back to code. The lists that
most stories add to are split, so a new entry is a new file and two stories
that each add one never touch the same lines.

| A new... | is a new file | assembled by |
|---|---|---|
| command in `satelle help` | `help/topics/commands/NNN-group/NNN-name.md` | `help.Assemble`: every fragment under the topic's directory, in name order |
| hub op | a file in `hub/` with `var _ = RegisterOp(Op{Name, Apply})` | `Command.Apply` runs it before the built-in ops; `Accepted` lists it in the hub's commands |
| session fact a hook reads from the environment | a file in `hook/` with a method on `Env` that returns `e.Var(NAME)` | `satelle hook` passes `Getenv: os.Getenv` once for every fact |
| `satelle doctor` check | a file in `cmd/satelle/` with `var _ = registerDoctorCheck(doctorCheck{Name, Run})` | `doctorCommand` runs every check in name order after its own report, before the observation log |
| step of the driver's sweep | a file in `driver/` with `var _ = registerSweepPass(sweepPass{Name, New})` | `sweep` runs every pass in name order once the outage is settled; `New` builds the pass for one driver and holds its state |
| part of the status frame | a file in `frame/` with `var _ = RegisterSection(Section{Name, Build})` | `Build` fills `Frame.Sections`; `status --json` writes each non-empty one as key `Name` after the built-in keys, in name order; `Frame.Section` reads it |
| behaviour's tests | a `_test.go` file named for the behaviour | `go test` |

A help fragment's number places it: a new command between `030-x.md` and
`040-y.md` is `035-z.md`, one after the last of its group takes the next ten,
and a new group is a new directory holding `000-group.md`, its heading line.
Each fragment ends with a newline, so the assembled topic is the fragments
joined. Two stories that pick the same number with different names both land,
ordered by name.

A hub op's arguments are its own type, carried in `Command.Args` and read with
`Command.DecodeArgs`; its answer is `ResultData(v)`, carried in `Result.Data`.
Neither adds a field to `Command`, `Result` or `Reply`, and a hub that does not
know the op refuses it as before.

## Measured

The conflicts measured from the ledger on 2026-12-20: the last 100 rebase
conflicts (`rebase:conflict` findings, 2026-12-16 to 2026-12-19), counted by the
paths each one names. Every path named five or more times:

| path | conflicts | entries that conflicted |
|---|---|---|
| `help/topics/commands.md` | 17 | command entries, most in Setup |
| `hub/protocol.go` | 11 | `Command` fields, `Apply` cases, `Reply` fields: one op each |
| `driver/driver.go` | 10 | `Driver` fields, sweep steps, and edits to the same lines of `sweep` and `Serve` |
| `cmd/satelle/harness.go` | 8 | the hook's `Env` literal: one session fact each |
| `cmd/satelle/doctor.go` | 7 | report lines and their imports: one check each |
| `hook/claude.go` | 7 | `Env` fields: one session fact each |
| `docs/SPEC-APPENDIX.md` | 5 | sync protocol sections; the file has since left `docs/` |
| `frame/frame.go` | 5 | `Frame` fields and the lines of `Build` that fill them |
| `hub/blank.go` | 5 | the `Commands` list: one op each |

Two stories that edit the same lines of one function still conflict: that is a
real conflict, and no split removes it.
