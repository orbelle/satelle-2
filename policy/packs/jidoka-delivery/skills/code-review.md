+++
rubric = ["acceptance-unmet", "scope-creep", "untested-path", "unsafe-change", "unclear"]
+++
Review the proposed diff against frozen acceptance, scope and test evidence. Return a verdict with a rubric ID and concrete evidence for each finding; a finding about an acceptance criterion names it in "criteria" (["AC2"]).

At an approval gate that is the station's only review, this review is the station's one review of the revision: raise a finding for each defect that blocks, and approve only when none does. When the weakening check reports findings, approve only if each is intended and justified.
