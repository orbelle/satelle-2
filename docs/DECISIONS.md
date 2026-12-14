# Decisions

Decision commands use named `Config.Policies`. Each policy declares one mode:

- `delegated`: the actor must hold `PerformerRole`; `resolve` applies the
  declared remedy once and returns the same record on replay.
- `decision`: `resolve` records one unsettled business choice with distinct
  options, evidence and a consequence; an actor with `ReviewerRole` must
  select one of the recorded options.
- `approval`: `resolve` opens one approval request; `answer` must come from a
  different actor with `ReviewerRole` and say `approved` or `rejected`.
  `consume` cannot treat a rejection as permission.
- `person`: `resolve` opens one action request; `answer` must come from a person
  with `PerformerRole` and include a receipt for the answer `performed`.

Evidence scope is the policy name, full policy declaration including `Version`,
subject and revision. Restarting or changing unrelated configuration
does not invalidate an answer. Changing the subject, revision or relevant policy
does invalidate it.

Person-action receipts are bound to the request scope, actor and answer:
`receipt:` plus the SHA-256 JSON digest of `{Scope, Actor, Answer}`. A verbal
approval or free-form performer claim is not a receipt. The digest uses compact
Go JSON with the keys in that order. It binds a statement to the authenticated
person, not a cryptographic signature or proof of an external physical action.

## Example: correct a missing intake field

With an intake check requiring `format` equal to `standard`, set this entry
in `Policies`:

```json
{"normalise":{"Mode":"approval","Field":"format","Value":"standard","PerformerRole":"worker","ReviewerRole":"reviewer","Version":"v1"}}
```

On a held item `a` missing `format`, the worker submits
`{"Op":"resolve","ID":"a","Policy":"normalise","Revision":"r1"}`.
The reviewer supplies `{"Op":"answer","ID":"<request ID>","Policy":"normalise","Answer":"approved"}`.
The original worker repeats `resolve` to apply the correction. With
`Mode: delegated`, the first resolve suffices. With `Mode: person` and
`PerformerRole: operator`, the personal action supplies the correction.
In all three cases the requesting worker must have intake authority and the
corrected fields must pass intake before work continues. `resume` cannot
supply a reserved missing field. A correction never overwrites submitted data.

For a standalone ruling, omit `Field` and `Value` and identify the exact
subject and revision on `resolve`. Use `consume` with the returned request ID,
`Policy`, `Fields.subject` and `Revision` to verify the same scope. Replays
do not append a new consumption event. A ruling is not a story approval.
