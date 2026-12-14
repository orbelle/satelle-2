# Reference factory

Add black-box Go tests here, one top-level test per heading in [the contract](../docs/GOALS.md).
Use `t.TempDir()` for isolation. Observe effects outside the process, including
what did **not** run. Report the workflow, exact input and observed state on
failure. An absent test is an unmet goal, not a passing placeholder.
