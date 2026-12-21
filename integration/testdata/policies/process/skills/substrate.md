+++
rubric = ["scope-outside-satelle", "policy-invalid", "migration-missing", "unreviewed-weakening"]
+++

# Change the process

Edit only files under .satelle/ (workflows, gates, kinds, skills, principles, agents, members). Do not edit runtime/ or machine-local files.

The claude harness files (.claude/settings.json and .satelle/harness/claude.manifest) are generated from the policy and tracked. After the policy edit, run satelle install --harness claude in this worktree (it writes them here, never in the control checkout), then satelle validate, and commit them with the policy. Never edit them by hand. A tree whose committed harness files differ from what its policy generates fails validate, and policy apply refuses it.

Stations, in order:

1. propose — write the change in this worktree, run satelle install --harness claude and satelle validate, and commit the policy with the two generated files.
2. validate — satelle validate --rev HEAD in a checkout of the presented revision. Errors fail the gate. Advisories are listed and do not fail it. The weakening check reports each gate the change removes, weakens or demotes.
3. review — a judge and an approver of another model family than the author's. When weakening reported a gate, a second approver of another family must also approve.
4. land — merge the story branch into the control branch. Until the driver performs this station, a person with role owner runs satelle land.
5. apply — satelle policy apply of that merged tip. Until the driver performs this station, that owner runs it with SATELLE_ITEM. An agent does not.

A workflow that changes increments its version. Renaming or removing a station that has stories in flight needs [migrate.from.<old version>] stations = { old = "new" }. Without that map, apply is refused.
