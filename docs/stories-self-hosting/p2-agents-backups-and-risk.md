# P2 Declare backups, unavailability and risk rules in agents.toml (process item)

**As** the factory owner,
**I want** satelle-2-factory's agents.toml to declare backups, unavailability patterns, probes and risk rules, and the code station to select by task and risk,
**so that** reviews continue overnight and stories reach the model their risk needs.

Process item in satelle-2-factory after 01 to 04 land and are installed (SPEC 22.3).

## Acceptance criteria

1. Given the item, then agents.toml declares `[agents.gemini.unavailable]` patterns for an expired Antigravity session and a quota, a probe, and `backup = ["gemini-grok"]` with a gemini-grok agent: harness grok, family google, model gemini-4-neon, read-only, `launch = ["grok", "-m", "gemini-4-neon", "--reasoning-effort", "high", "-p", "{prompt}"]`, a probe and its own unavailable patterns (the owner's choice, 2026-12-16, README question 2; SPEC 22.3). Its spend is marked as the owner says.
2. Given the item, then `[agents.claude.unavailable]` patterns are declared, and a claude backup only as the owner decides.
3. Given the item, then `[[selection.risk]]` raises satelle-2-infra stories and stories tagged surface:kernel, surface:hub or surface:auth to high, and `escalate_on_rework = true`.
4. Given `[agents.claude]`, which declares no `suited_to` or `max_risk` in satelle-2-factory today, then the item adds both (claude suited to code, max_risk high), so selection by task and risk finds it.
5. Given the delivery and driven workflows, then the code station declares `task = "code"` and a risk instead of `agent = "claude"`, at a new workflow version with in-flight items mapped, and `satelle validate --plan` shows the selection.
6. Given `satelle doctor --agents --live` on the factory host, then every launch and probe is reported working before apply.

## Out of scope

Kernel changes.
