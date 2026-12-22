# Entries: where a new one goes

Stories land in parallel. When two of them append to the same list in the same
file, the second one to merge conflicts and goes back to code. The lists that
most stories add to are split, so a new entry is a new file and two stories
that each add one never touch the same lines.

| A new... | is a new file | assembled by |
|---|---|---|
| entry in the `commands` help topic | `help/topics/commands/NNN-group/NNN-name.md` | `help.Assemble`: every fragment under the topic's directory, in name order |
| hub op | a file in `hub/` with `var _ = RegisterOp(Op{Name, Apply})` | `Command.Apply` runs it before the built-in ops; `Accepted` lists it in the hub's commands |
| part of the status frame | a file in `frame/` with `var _ = RegisterSection(Section{Name, Build})` | `Build` fills `Frame.Sections`; the frame's JSON writes each non-empty one as key `Name` after the built-in keys, in name order; `Frame.Section` reads it |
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

Two stories that edit the same lines of one function still conflict: that is a
real conflict, and no split removes it.
