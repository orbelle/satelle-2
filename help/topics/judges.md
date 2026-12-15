Judges: independent review by an agent of another model family, from an ordered roster.

MECHANISM

A judge gate launches a panel from its roster with the rubric skill, the item, the diff and the evidence, never the
performer's conversation. The first legal roster entry judges: a family different from every performer's on the
workflow, installed, not waiting on a quota reset. When it reports quota or cannot launch, the next legal entry
judges at once and no round is counted (infrastructure is not a verdict). A returned verdict is final for the round.
The verdict is the last JSON object on stdout:

    {"verdict":"reject","findings":[{"id":"untested-path","text":"No test covers an expired lease."}]}

Finding ids are the rubric ids declared in the skill's front matter; Jidoka counts repeats by them.

FORMAT: [rosters] in agents.toml; the gate names roster, skill, panel and combine.

~~~toml
# .satelle/agents.toml
[agents.claude]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}"]

[agents.gemini]
harness = "agy"
family = "google"
launch = ["agy", "-p", "{prompt}"]
read_only = true

[agents.grok]
harness = "grok"
family = "xai"
launch = ["grok", "-p", "{prompt}"]
read_only = true

[rosters]
code-review = ["gemini", "grok"]
~~~

    # .satelle/skills/code-review.md front matter
    +++
    rubric = ["acceptance-unmet", "scope-creep", "untested-path", "unsafe-change", "unclear"]
    +++

DIAGNOSTICS

Error: a roster that cannot fill the panel outside the performers' families ("independent judgement is
impossible"); an undeclared agent in a roster. Advisory no-independent-check: performers' work reaches no judge
of another family (reported only when no error already names the cause).
Ask the user which harnesses of another family are installed before choosing a roster.

STATUS IN THIS BUILD: rosters and independence are validated; judges are launched from a later stage.
