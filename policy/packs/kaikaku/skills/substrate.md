+++
rubric = ["scope-outside-satelle", "policy-invalid", "migration-missing", "unreviewed-weakening"]
+++

# Change the process

Edit only files under .satelle/ (workflows, gates, kinds, skills, principles, agents, members). Do not edit runtime/ or machine-local files.

Stations, in order:

1. propose — write the change in this worktree.
2. validate — satelle validate --rev on this branch. Errors fail the gate. Advisories are listed and do not fail it.
3. review — a judge and an approver of another model family than the author's.
4. land — merge the story's pull request into the control branch.
5. apply — satelle policy apply of that merged tip. The workflow runs it. A person does not.

A workflow that changes increments its version. Renaming or removing a station that has stories in flight needs [migrate.from.<old version>] stations = { old = "new" }. Without that map, apply is refused.
