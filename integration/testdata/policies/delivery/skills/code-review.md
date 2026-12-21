+++
rubric = ["acceptance-unmet", "scope-creep", "untested-path", "unsafe-change", "unclear"]
+++
Review the proposed diff against frozen acceptance, scope and test evidence. Return a verdict with a rubric ID and concrete evidence for each finding; a finding about an acceptance criterion names it in "criteria" (["AC2"]).

When the weakening check reports findings, approve only if each is intended and justified.

In a resolution review, judge only whether the resolution keeps both sides: the story's change as it passed and main's change. Raise no finding outside the resolution: a finding locates one of the resolved files.
