# P1 Write satelle-2-factory's constitutions (process item)

**As** the factory owner,
**I want** the factory, satelle-2 and satelle-2-infra to each have a constitution,
**so that** every agent knows Satelle is the kernel and the process is substrate, and what each repository is for.

Process item in satelle-2-factory (SPEC 13, 22.2). satelle-2-factory has no substrate workflow yet (none of delivery, driven, goal, infra or release has an apply station), so until one is added this item's revision is reviewed as a pull request and applied by the owner's satelle policy apply (SPEC 4.4); once a substrate workflow is applied, process items take that route instead. The factory file can be applied now: the driver's prompt already carries .satelle/constitution.md; the member files take effect with 05 and 06.

## Acceptance criteria

1. Given the item, then it adds `.satelle/constitution.md` stating: this repository is the control repository of the Satelle 2 factory, governing satelle-2 and satelle-2-infra; Satelle is the kernel and workflows, gates, skills, principles and this constitution are substrate; process changes only as governed work; one item stops, others continue; the operator is reached through a request, never as the default approver; no gpt or grok models (the owner's ruling; it is about models, so the grok CLI running a Gemini model is allowed, SPEC 22.3).
2. Given the item, then it adds `.satelle/members/satelle-2/constitution.md` stating: satelle-2 is the kernel (the satelle CLI, satelle serve and satelle-dev, one Go module); it knows how to run a workflow, never which; nothing about this factory's process is compiled in; process belongs in .satelle/ of a control repository; SPEC.md is the direction and stories implement it.
3. Given the item, then it adds `.satelle/members/satelle-2-infra/constitution.md` stating: satelle-2-infra hosts the Satelle 2 server on Fly.io (organisation satelle-2); it builds no images and never touches 1.x's satelle-server resources or satelle.dev's apex, www and api records; secrets live in Infisical and never on argv or in logs.
4. Each file is under 4 KB and names principles rather than restating them; `satelle validate --rev HEAD` reports no constitution error.
5. The item is reviewed by the constitution judge and approved by a reviewer of another family (and, once 08 lands, the second approval).

## Out of scope

Kernel changes (05 to 08).
