# A small factory to start from

A request goes in, a change comes out: built and tested by one agent, reviewed by another, and landed. This page says what each part is for, what to change first, and what is known of the numbers.

## The workflows

- **request** is the inbox. An agent reads what somebody wishes and raises the stories that it needs. The request is closed when they have ended. One that cannot be understood waits at `aside`.
- **delivery** builds a story, tests it and has it reviewed. Then the story waits for a release.
- **release** takes one story at a time, merges it into the branch, tests the result and lands it. When that fails, the story goes back to be built again.
- **substrate** does the same for a change of `.satelle`, which is the process itself, and puts it in force. The gate `scope` keeps such a change out of delivery.
- **hooks** installs the hooks of Satelle with a command and commits what that wrote. The change is validated and reviewed, and lands without a release. When all hooks are there, the story ends without a commit. When the installer fails, or git ignores a file that it writes, the story waits at `blocked` with the reason.
- **upkeep** looks at the disk of each machine and says when it is nearly full.

A story that fails too often, or cannot go on, waits at `blocked` for the orchestrator, who is a person or their agent session.

## The roles

- **lead** hands out the work, and reads requests. It changes no code and runs no tests of a change.
- **worker** builds, tests, reviews and lands.

A machine without a role does everything, so one machine is enough. Roles matter from the second one on.

## The types of machine

- **server** is a machine that only does stories, and may be loaded to the full.
- **balanced** is one that somebody also works at. It is loaded less, and is the type of a machine that names none.

## The hooks

A hook is a command that an agent program runs by itself in a session that you open here. There are two:

- The brief tells the session what waits.
- `owns` keeps the session from commands that belong to another repository. It is of use once there is an `owns.toml`.

`satelle init` has written them all:

| File | Program | Hooks |
|---|---|---|
| `.claude/settings.json` | `claude` | the brief and `owns` |
| `.grok/hooks/satelle.json` | `grok` | `owns` |
| `.agents/hooks.json` | `agy` | the brief and `owns` |
| `.pi/extensions/satelle-brief.js` | `pi` | the brief |
| `.pi/extensions/satelle-owns.ts` | `pi` | `owns` |

Commit them with `.satelle` at the start. A later change of them, such as after an update of Satelle, lands by a story of the category `hooks`. Ask for it with `satelle request`, or raise it with `satelle story new`. No agent writes these files by hand.

## What to change first

1. Give the repository a git remote `origin` that holds the branch. Every machine must be allowed to push to it.
2. In `satelle.toml`, give your name under `people` the role `["owner"]`, and add a table `[apply]` with `workflow = "substrate"` and `by = ["owner"]`.
3. In `skills/session.md`, write what the factory is for in place of the line that begins with `FILL IN`. An agent session that you open here is told that text, at most 4,000 characters, once it is applied. `satelle init` does not take the setting for it over, so add this table to `satelle.toml`:

   ```toml
   [session]
   skill = "session"
   ```

4. Put the name of your repository from `satelle.toml` in place of `fill-in`, in `workflows/factory.toml` and `skills/request.md`.
5. Write in `scripts/test` how the repository is tested. Until then nothing lands.
6. Name in `agents.toml` the programs and models that you have. The two agents stay of different families, or the review is refused.
7. Commit `.satelle` and the files of hooks, and push. Run `satelle check`, and then, yourself at a terminal, `satelle apply --first "a new factory"`. Later changes of `.satelle` are stories of the category `substrate`, and later changes of the hooks are stories of the category `hooks`.
8. With a second machine, give each its `can_run` and `machine_type` in `machines.toml`, or start a worker with `SATELLE_CAN_RUN` and `SATELLE_MACHINE_TYPE`.
9. Before mail or a service may send requests, add a step to `request` that asks a person.
10. If something is to be published, add a step for it to `release`, after `land`.

## What was measured

Both were seen at a factory at work. They show what it costs to do without the choice. The gain afterwards was not measured.

- **Reviews and short looks need no place** (`no_place`). On 2026-12-30 a short check had not begun after 34 minutes, because tests held the places. A pull request and three reviews waited too.
- **Code and tests are on the worker, and sessions that only read need no place.** On 2026-12-31, from 08:51 to 09:16 UTC, a machine with 4 processors and 8 GB had three stories at once. The agent sessions together used 8 seconds of processor time. Three test runs left the processors idle 0% of the time in 97% of the samples. The test gate took 24.4 minutes, the median of 33 runs that day.

## What is a first guess

None of these was measured:

- 3 rounds before a story is blocked, or a release or a change of the hooks that cannot land
- the limits: 90 minutes for the coder, 20 for a review, 60 for the tests
- at most 5 stories from one request
- one story in a release, and one release at a time
- upkeep every 6 hours, and a disk that is 90% full
- the type `server` for a worker
- the two models, and the effort `high` of the reviewer
