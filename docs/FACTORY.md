# What a factory is made of

Read this page first. `satelle help factory` prints it, and it is online as
<https://github.com/orbelle/satelle-2/blob/main/docs/FACTORY.md>. The long pages that it names are beside it there. They are
the reference: read the part you need, when you need it.

A factory is a git repository with a folder `.satelle`. The files in that folder say how work is done. Satelle is the
program that carries it out. Stories go in, and changes that passed their gates come out.

## How work goes

1. **A story is at a step.** It asks for one change, and begins at the first step of its workflow.
2. **The step does the work.** An agent, a script or a person does it. A step has one of these, or none when it only waits.
3. **Its gates judge the work.** A gate is a script, an agent that reads the work afresh, or a person. Each gate gives
   a verdict on the revision that the step left.
4. **The verdict decides the next step.** The step names one for each: `pass` when the work and all its gates passed, `fail`
   when one failed, and `stuck` when one could not be done. Without `fail` the story stays where it is until it changes.
   A step with `end` ends the story.
5. **The ledger keeps each of these**: what started, on which revision, what it gave and why, and where the story went. An
   entry is never changed. `satelle log ID` shows those of one story.

A script gives its verdict by its exit code: 0 is passed, 75 is could not be done, and any other is failed. What it prints
is the reason, and the agent that works on the story next is given it. An agent gives a verdict with a reason.

More: [Steps](SUBSTRATE.md#steps), [Gates](SUBSTRATE.md#gates),
[What a script is given](SUBSTRATE.md#what-a-script-is-given), [What an exit code means](SUBSTRATE.md#what-an-exit-code-means).

## Who decides what

**Satelle is the kernel.** It takes the stories, gives each a folder of its own to work in, starts the work of its step,
asks the gates, moves the story by the verdict and writes the ledger. It chooses the machine, and how much runs at once
within the limits that are set. It knows no workflow, step, gate or agent by name.

**The files of the factory decide the process**: which steps there are and in which order, who does each, what judges it,
where a failure leads, which agents and models work, what they are told, and when a person is asked.

So to change how work is done, change a file. It counts once it is committed and `satelle apply` has put that commit in
force. Until then the factory goes on as before.

## The files

A factory has to have `satelle.toml` and one workflow. Add another file when something needs it.

| In `.satelle` | What it is for | Needed |
|---|---|---|
| `satelle.toml` | The name of the factory, its repositories, its people, and how secrets are read. | always; one repository has the path `.` |
| `workflows/*.toml` | The steps, the gates, and which story takes which workflow. Also queues, schedules and principles. Any number of files with any names. | always, at least one |
| `.gitignore` | Keeps `runtime/` out of git. | to keep the ledger out of your commits |
| `scripts/` | The scripts that steps, gates and secrets name, each executable. | when a file names a script |
| `agents.toml` | The agents: for each its program, its model and its time limit. | when an agent works or reads |
| `skills/NAME.md` | What an agent is told at a step, or a reader at a gate. | when a step or gate names a skill |
| `machines.toml` | How many stories each machine takes, and what each can run. | no |
| `tools.toml` | The programs that the work needs, each in one version. | no |
| `owns.toml` | Which repository owns which command, so that the agents of others are refused it. | no |
| `runtime/` | The ledger, the work folders and what Satelle notes for itself. Satelle makes it. Change nothing in it. | never in git |

All but `runtime/` is committed. A secret is in none of these files: `satelle.toml` names a script that prints it.

More: [satelle.toml](SUBSTRATE.md#satelletoml), [The workflow files](SUBSTRATE.md#the-workflow-files),
[agents.toml](SUBSTRATE.md#agentstoml), [machines.toml](SUBSTRATE.md#machinestoml), [tools.toml](SUBSTRATE.md#toolstoml),
[owns.toml](SUBSTRATE.md#ownstoml).

## The smallest factory that works

It has one step that a script does, and one gate that a script judges. It needs no agent, no account and no server. In an
empty folder, write these files. In a repository that is there already, `satelle init` writes the first two for you.

`.satelle/satelle.toml`

```toml
name = "hello"

[repositories.hello]
path = "."
branch = "main"
```

`.satelle/.gitignore`

```text
/runtime/
```

`.satelle/workflows/delivery.toml`

```toml
name = "delivery"
start = "write"

[steps.write]
command = "write"
gates = ["check"]
pass = "done"
fail = "write"

[steps.done]
end = true

[gates.check]
command = "check"

[workflows]
default = "delivery"
```

`.satelle/scripts/write`

```sh
#!/bin/sh
echo "hello" >> hello.txt
```

`.satelle/scripts/check`

```sh
#!/bin/sh
[ "$(wc -l < hello.txt)" -ge 2 ] || { echo "hello.txt needs two lines"; exit 1; }
```

`story.toml`

```toml
title = "Say hello twice"
text = "The file hello.txt says hello on two lines."
```

Then run this in the folder. The last command works until you stop it with Ctrl+C:

```sh
git init -b main
chmod +x .satelle/scripts/write .satelle/scripts/check
satelle check
git add .
git commit -m "Start the factory"
satelle apply
satelle story new story.toml
satelle serve
```

In a second terminal, `satelle story ls` shows the story at `done`, and `satelle log` how it came there: `write` ran, `check`
failed because there was one line, `write` ran again, and `check` passed.

## Where to go on

- Set up a factory with commands, as the next page to read:
  [From nothing to the first finished story](START.md#from-nothing-to-the-first-finished-story).
- Have an agent do the step: [agents.toml](SUBSTRATE.md#agentstoml), and `agent` and `skill` under [Steps](SUBSTRATE.md#steps).
- Have another agent judge it: `review` and `agents` under [Gates](SUBSTRATE.md#gates).
- Work on another repository: `repositories` under [satelle.toml](SUBSTRATE.md#satelletoml), and
  `repository` in [A story file](SUBSTRATE.md#a-story-file).
- Ask a person: [The question of a gate](SUBSTRATE.md#the-question-of-a-gate).
- Land stories together, or do work that recurs: [Queues](SUBSTRATE.md#queues), [Schedules](SUBSTRATE.md#schedules).
- Move a story that stopped: [Act on a story](RUN.md#act-on-a-story).
- Keep it running, and use more machines: [The service](RUN.md#the-service),
  [From one machine to several](MACHINES.md#from-one-machine-to-several).
- Grow it, when a sign shows that you need more: [From one machine to an enterprise](STAGES.md#from-one-machine-to-an-enterprise).
- Why it is made this way: [What Satelle is](PRINCIPLES.md#what-satelle-is).

`satelle help` lists every command, `satelle status` shows what needs you, and `satelle doctor` finds what is wrong.
