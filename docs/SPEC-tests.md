# SPEC tests

Each row names a statement of `docs/SPEC.md`, quoted exactly under its section, and the test, gate or raised story that shows it. `docs/spec_test.go` holds every row to the SPEC.

| Section | Statement | Shown by |
| --- | --- | --- |
| BDD | Given a test, then it is a requirement test, naming the SPEC statement or story criterion it shows, or an implementation test. | story sto_5085d2e0 |
| BDD | Given a requirement test, then it changes only through the story that owns it or a story that supersedes that one. | story sto_59670741 |
| BDD | Given an implementation test, then any story may change it, and it holds no other story. | story sto_59670741 |
| BDD | Given a requirement test whose statement or criterion no longer exists, then it is reported as stale. | story sto_5085d2e0 |
| Durable workers | Given work that any worker may take, then one worker takes it, and it is recorded done once. | story sto_c1e854d5 |
| Durable workers | Given a scheduled task, when it falls due, then it becomes work that a worker pulls. | story sto_b232a20d |
