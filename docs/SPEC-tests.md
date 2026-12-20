# SPEC tests

Each row names a statement of `docs/SPEC.md`, quoted exactly under its section, and the test, gate or raised story that shows it. `docs/spec_test.go` holds every row to the SPEC.

| Section | Statement | Shown by |
| --- | --- | --- |
| BDD | Given a test, then it is either a requirement test, naming the one statement or story criterion it shows, or an implementation test. | story sto_5085d2e0 |
| BDD | Given a requirement test, then it changes or is removed only through the story that owns or supersedes its criterion; a story that touches another's is held. | story sto_59670741 |
| BDD | Given an implementation test, then the agent changing that code may change or remove it, and it holds no other story. | story sto_59670741 |
| BDD | Given a requirement test whose statement or criterion no longer exists, then it is reported as stale. | story sto_5085d2e0 |
| Durable workers | Given work that any worker may take, then one worker takes it, it is recorded done once, and no other worker runs it; a worker that stops before finishing is replaced as for a story. | story sto_c1e854d5 |
| Durable workers | Given a task the operator has scheduled, when it falls due, then it becomes work that a worker pulls; no person or outside push starts it. | story sto_b232a20d |
| Hosting | Given a factory's declared hosts, each running its max_parallel sessions, then the hub carries that load within its machine's CPU baseline, answers every command within its bound and fails no request. | test cmd/perf.TestAC2LoadFailsWhenMeanCPUExceedsTheBaselineAnyRequestFailsOrACommandP95ExceedsItsBound |
