# SPEC tests

Each row names a statement of `docs/SPEC.md`, quoted exactly under its section, and the test, gate or raised story that shows it, or none yet where no requirement test shows it. `docs/spec_test.go` holds every row to the SPEC.

| Section | Statement | Shown by |
| --- | --- | --- |
| BDD | Given a test, then it is either a requirement test, naming the one statement or story criterion it shows, or an implementation test. | story sto_5085d2e0 |
| BDD | Given a requirement test, then it changes or is removed only through the story that owns or supersedes its criterion; a story that touches another's is held. | story sto_59670741 |
| BDD | Given an implementation test, then the agent changing that code may change or remove it, and it holds no other story. | story sto_59670741 |
| BDD | Given a requirement test whose statement or criterion no longer exists, then it is reported as stale. | story sto_5085d2e0 |
| Durable workers | Given work that any worker may take, then one worker takes it, it is recorded done once, and no other worker runs it; a worker that stops before finishing is replaced as for a story. | story sto_c1e854d5 |
| Durable workers | Given a task the operator has scheduled, when it falls due, then it becomes work that a worker pulls; no person or outside push starts it. | story sto_b232a20d |
| Durable workers | Given a worker holding a story, when the server is slow or unreachable, then the worker runs that story's stations, gates and agents at the speed of its own CPU and IO, and what it recorded reaches the server once the server answers. | none yet |
| Durable workers | Given two workers that each recorded acts for the same story, then the server keeps the first to arrive and refuses the second's whole; nothing is merged or re-ordered, and the refused acts are kept and reported. | none yet |
| Durable workers | Given work no worker holds yet, then taking it needs the server's answer, and nothing else does. | none yet |
| Hosting | Given a factory's declared hosts, each running its max_parallel sessions, then the hub carries that load within its machine's CPU baseline, answers every command within its bound and fails no request. | test cmd/perf.TestAC2LoadFailsWhenMeanCPUExceedsTheBaselineAnyRequestFailsOrACommandP95ExceedsItsBound |
