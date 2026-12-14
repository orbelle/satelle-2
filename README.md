# Satelle 2

A fresh implementation of a Jidoka software factory. Detect abnormal work where
it originates, stop only what is affected, and correct the process that let it
happen. Operators supply missing judgement, authority or capability, not routine
supervision.

**Status: development baseline, not a releasable factory.** This repository is
independent of Satelle 1.x. It contains the design brief, initial release
contract and a tested checker for missing goal evidence. The product scenarios
are deliberately outstanding. There is no production connection or rollout.

## Start here

1. Read [the development brief](docs/BRIEF.md) for authority and boundaries.
2. Read [the release contract](docs/GOALS.md) before choosing a design. It is
   the original acceptance target, not a list of implementation tasks.
3. Build one working path through a disposable factory first: reject a bad
   input, correct it, resume, and prove a second item continued independently.
   Exercise that path with a different workflow without changing the kernel.
4. Extend the same factory through approval, candidate failure, recovery and
   release. Re-run the contract after each integrated change. Track progress by
   demonstrated outcomes, not closed stories.

## Local checks

Go 1.25+ and Make. No Satelle installation, cloud account or PR required.

```sh
make test           # unit and integration tests, including the checker
make release-check  # mandatory before release; initially exits nonzero
```

Run from the repository root. Use `go test -count=1 ./...` for detailed failures.
Put unit tests beside the code and integration tests under `integration/`.
Implement each contract heading `G01`, `G02`, ... as a top-level `TestG01`,
`TestG02`, ... in `acceptance/`. Use real product interfaces with local fixtures
at external boundaries. No manual pass file, skipped scenarios or stubs.

The release check runs fresh Go tests and checks the results against the
contract. It detects missing tests, not meaningless assertions. Before release
an independent evaluator must check the evidence against the original intent,
including what the tests actually exercise. See [release procedure](docs/BRIEF.md#initial-release).
