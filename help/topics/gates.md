Gates are the obligations a station presents to: check, judge, approval, word.

MECHANISM

When a station presents, the driver runs its gates against the exact revision. Evidence is bound to revision,
policy and gate digest; an agent's own report of a pass is never evidence.

    check      a named command (exit 0 passes) or a builtin, run on a clean detached checkout of the revision
    judge      a read-only panel from a roster, of a family other than every performer's (satelle help judges)
    approval   a principal holding role, distinct from every performer; by default a reviewer agent
    word       a person principal holding role; never an agent

Builtins: fields (predicates on item fields: present, equal, matches), scope (git diff base..revision within the
station's scope), policy-validate, migration-preview, weakening, coverage.

FORMAT (.satelle/gates.toml)

    kind, command | builtin, fields, skill, roster, panel, combine, role, timeout, mode

EXAMPLE: a story-shape check at intake, a unit check, and an approval by a reviewer agent.

~~~toml
# .satelle/satelle.toml
name = "service"

[members.self]
origin = "git@github.com:me/service.git"

[members.self.commands]
test = "go test -race ./..."
~~~

~~~toml
# .satelle/gates.toml
[gates]
story-shape = { kind = "check", builtin = "fields", fields = [
  { field = "intent", op = "present" },
  { field = "acceptance", op = "matches", value = "(?m)^- Given .+ when .+ then " } ] }
unit = { kind = "check", command = "test", timeout = "15m", mode = "enforce" }
approve = { kind = "approval", role = "reviewer" }
~~~

DIAGNOSTICS

Errors: an unknown kind or builtin; a check with neither or both of command and builtin; fields on anything but
the fields builtin; an empty fields list or a bad regular expression; a command no member declares; a judge with
no skill or an empty roster; an approval or word with no role; an invalid timeout or mode.
With hub grants: an approval role no non-performer holds.
Advisory no-stop-at-source: a tree-writing station's output reaches a judge or approval before any named-command
check; put the test check first, so a reviewer is never the first to find a failing test.

STATUS IN THIS BUILD: checks run in observe mode. Validation warns when a check resolves to enforce;
would_refuse records both the resolved mode and applied_mode. A fields-only start station runs at story new,
without waiting for the host suite slot. Policy apply places existing stories without running gates.
Run a presented judge or agent approval station with satelle judge ID (satelle help judges).
Automatic dispatch and word gates come later.

A named check runs via sh -c in a fresh detached checkout (default timeout 15m; queue time excluded).
Exit 0 passes. A failed check can print SATELLE-FINDING ID TEXT lines. Once the shell starts, nonzero
exits, signals and timeouts reject. Output cannot declare an infrastructure wait. Only host-observed
problems (queue, checkout, launch or cancellation) wait without spending a round. Output is captured
up to 16 MiB; the result flags truncation. The Nth rejection with rounds=N would hold; earlier ones would
return. In observe both follow next. Use satelle status --observe and satelle classify EVENT tp or fp.
