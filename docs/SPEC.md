# Satelle

Satelle is an AI software factory: stories go in, reviewed and released changes come out, built by agents on durable remote workers.

Satelle is a quality system: the process is itself work, reviewed and improved as it runs.

Satelle is the kernel. It implements the operator's workflow as the operator determines it. Satelle adds flavour, not content. The second Kernel statement is the test of this.

BDD, Jidoka, Kaizen and Kaikaku are the flavour. They are the kernel's own principles, the sections below state them, and they hold in every factory. The operator's content is added to them and does not switch them off.

Every statement below is a behaviour that a test or a gate can show to hold. A statement that names a mechanism, a storage layout, a product or a number is design and does not belong here. Design lives with the stories and the code, and is free to change.

## Kernel

- Given a workflow the operator has defined, when a story is placed on it, then Satelle runs the stations, gates and agents that workflow names and no others.
- Given a workflow, gate, skill, principle or agent pool, then it is the operator's content, and Satelle works unchanged when the operator replaces it.
- Given a story at a station, when its gate results are recorded, then only Satelle moves the story; an agent cannot move, approve past or close its own work.
- Given a role, then only a person grants it; nothing in a branch or on a worker grants one.

## BDD

- Given a story, then it states one behaviour and its acceptance criteria, each naming the test or gate that shows it.
- Given a raised story, when work begins, then its acceptance criteria change only by a superseding story.
- Given a story, then it is done only when its change has landed and every criterion is shown on the landed revision.
- Given a test, then it is either a requirement test, naming the one statement or story criterion it shows, or an implementation test.
- Given a requirement test, then it changes or is removed only through the story that owns or supersedes its criterion; a story that touches another's is held.
- Given an implementation test, then the agent changing that code may change or remove it, and it holds no other story.
- Given a requirement test whose statement or criterion no longer exists, then it is reported as stale.
- Given a piece of work, then no agent reviews its own.

## Jidoka

- Given a gate failure, or a write outside the story's workspace, when it is detected, then that story is held at that point with the evidence.
- Given one held story, then every other story continues.
- Given a held story that needs a person, then the person is asked through one request, and can answer it without access to the worker.
- Given a factory that as a whole cannot make progress, then the operator is told at once, with the cause.
- Given any story, when a person stops, resumes or cancels it, then that takes effect in the session running it.

## Kaizen

- Given a finished story, then it is reviewed for what the process should learn from it.
- Given a review finding, then it becomes a story or is recorded as declined; it is not lost.

## Kaikaku

- Given a change to the process itself, then it is made as a story, reviewed, and takes effect only when applied.
- Given a story held because the process is at fault, when the process is fixed, reviewed and applied, then the story is checked against the new process and continues under it.
- Given an applied process change, then every story in flight runs its next station under the process now in force.
- Given a process change made by another factory, when it arrives, then it enters this factory as work in its intake, and is reviewed and applied like any other.
- Given a factory that is itself broken, then a fix can still be built, reviewed and delivered without it, and is recorded once it returns.

## Delivery

- Given a member's main, then it changes only by a landing, and a change lands only at the exact revision whose gates passed.
- Given a release, then it is made only from a revision that passed the integration tests at the size of a working factory.
- Given a change that passed its gates and its review by another model family, then an agent approves it and it lands with no person's approval, unless the operator's risk rule for that change asks for a person.

## Durable workers

- Given a factory, then every worker sees the same record once the server has it, and nothing recorded is ever changed or lost.
- Given a worker holding a story, when the server is slow or unreachable, then the worker runs that story's stations, gates and agents at the speed of its own CPU and IO, and what it recorded reaches the server once the server answers.
- Given two workers that each recorded acts for the same story, then the server keeps the first to arrive and refuses the second's whole; nothing is merged or re-ordered, and the refused acts are kept and reported.
- Given work no worker holds yet, then taking it needs the server's answer, and nothing else does.
- Given a worker that stops without warning, when another worker is available, then the stopped worker's stories are finished from the record and the pushed work, with nothing redone that was recorded as done.
- Given a new worker, when it is started by an agent with no person present, then it joins the factory, proves it can complete the workflows it will run, and takes work.
- Given a worker, then it holds only the work that is open; history is read on request.
- Given a factory of any age, then the cost of a command, a read or a sync depends on what changed, not on how much the factory has ever recorded.
- Given the workflows the operator has defined, then different workers may run different workflows, and the number of workers may change with the load.
- Given work that any worker may take, then one worker takes it, it is recorded done once, and no other worker runs it; a worker that stops before finishing is replaced as for a story.
- Given a task the operator has scheduled, when it falls due, then it becomes work that a worker pulls; no person or outside push starts it.
- Given a story, then what its agents cost is recorded and visible to the operator.
- Given a secret, then it never enters the record, a log or a prompt.

## Hosting

- Given a factory's declared hosts, each running its max_parallel sessions, then the hub carries that load within its machine's CPU baseline, answers every command within its bound and fails no request.

## How Satelle is written

- Given Satelle's code or Markdown, then it carries no comments; names, tests and the text carry the meaning.
- Given text that Satelle or a factory hands to an agent, then it states facts and the behaviour required, never a standing instruction; what an agent may not do is refused by the kernel or held by a gate.
- Given the text a factory hands to an agent at the start of a session, then its size is reported, and it stays within the limit the operator set.
- Given a principle, skill, gate, station or command that no story used over the review period, then the review reports it for removal.
- Given a change that adds a principle, skill, gate, station or command, then it names the SPEC statement it serves and what it replaces or why nothing existing serves.
- Given text that Satelle or a factory hands to an agent, then each part states a fact of this factory that the agent cannot know, or a correction where this factory differs from common practice; a part that restates common practice is reported for removal.
- Given a need that a long-established, widely used tool already meets, then Satelle uses that tool and adds no mechanism of its own.

## Improving on v1

- Given a behaviour Satelle 1 had, then Satelle 2 has it, improves it, or records why it was dropped in the v1 parity list.

The v1 parity list:

| v1 behaviour | In Satelle 2 |
| --- | --- |
| Local-first transport: a worker records each act on its own disk first, and the work it holds never waits on the server | Kept |
| The 30 s sync pass that sends what a worker recorded to the server | Kept |
