# Factories on machines of your own

Satelle works on the machines that you give it. It judges their load and starts less when they are busy. It does not
own, rent or repair them. This page says what a factory costs a machine, what to set, and how to tell a busy machine
from a broken one. [Running a factory](RUN.md) has the commands, and [The files of a factory](SUBSTRATE.md) has every key.

## From one machine to several

**One machine.** Start here: see [One machine](RUN.md#one-machine) and [The service](RUN.md#the-service). It is enough
for as long as work that is ready finds a place.

**Several machines.** A second one is worth it when `satelle status` often shows work that is ready and has no place,
and gives the load as the reason, or when somebody works at the first one and it is slow for them. It does not help while
stories wait for an agent at its limit, for a person or for another story. See
[Sign a machine in](RUN.md#sign-a-machine-in) and [Make another machine a worker](RUN.md#make-another-machine-a-worker).

**Machines that are started when needed.** They are worth it when places are short only now and then, or when heavy steps
should stay off the machines of people. Each start costs the time to clone the repositories and to install the tools, so
they do not pay for a few short steps. See [What a remote is](#what-a-remote-is) below, [Remotes](RUN.md#remotes) and
[A worker in a container](RUN.md#a-worker-in-a-container).

## What loads a machine

Tests, builds, browsers, databases and containers load a machine, and several of each run at once when several stories
do. The agents do not: a session mostly waits for an answer. What an agent starts, such as a build or a test run, is
load like any other.

These figures are from a factory at work, on a laptop with 4 cores, 8 threads and 32 GB of memory:

| What | Measured |
|---|---|
| An agent session, 4 looked at, 147 to 336 seconds old | at most 2 s of processor time each, and 180 to 195 MB of memory for the agent program |
| A build of one Go program, `satelle`, with an empty build cache | 24 s, with 95 s of processor time: 4 threads on average |
| One browser without a window, with an empty page | 15 processes, about 350 MB together |
| One Postgres container of the tests | about 70 MB when quiet, 125 MB at work |
| The test check of a story, with about no other one beside it | 191 s, the median of 82 |
| The same with about one other beside it | 301 s, the median of 74 |
| The same with about two | 394 s, the median of 10 |
| The same with three or more | 611 s, the median of 17 |
| A finished story, the median of 182 | 39 min of agent sessions and reviews, 10 min of commands and tests |
| The service with all that it started, over 56 hours | 3.3 of the 8 threads on average |
| Why the number of stories at once changed, 796 times in 3 days | 748 times the load, 43 the history, 5 the hard limit |

So a test check took three times as long beside three or more others. More at once is not always more in an hour.

How they were taken:

- The times are from the start to the finish of each step and gate in the ledger, over three days in December 2026. The
  number beside a test check is the mean number of other test checks that ran on the same machine during it.
- The processor time of the service is `cpu.stat` of its control group, divided by the time since it started. A service
  can work for more than one factory, so this is not what one story costs.
- The sessions are from `ps`, the build from `time`, the container from `docker stats`, and the browser from `Pss` in
  `/proc/PID/smaps_rollup`, which counts shared memory once.
- They are one sample of one machine, and other work ran beside the build and the sessions. They show proportions and
  promise nothing.

Take your own in the same way: `satelle log --json` has the time of each start and finish, `docker stats` the
containers, and `systemctl --user status satelle` the processor time and memory of the service on Linux.

## What to set, in this order

Change one thing, and watch it for a day before the next.

1. **The most stories of a machine.** `max_stories` is how many a machine takes at once. Without it, or with `-1`, the
   load decides: a machine begins with one, and takes one more only while all its places are taken and it is within the
   limits of its load. Leave it so at first, and give a number to a machine that shall never take more. `max_stories`
   in `machines.toml` is the most, for all machines or as `machines.NAME.max_stories` for one, and the running setting
   moves within it. A program from before cannot read `machines.toml` with this key: update every machine, then the
   server, and only then write it. `parallel.limit` is the most of the whole factory. With the table `parallel` in
   `satelle.toml` you may leave it out: then each machine that joins adds its own places. See [Change how much
   runs](RUN.md#change-how-much-runs).
2. **The limits of its load.** A machine takes fewer items while it is busy, with a number as with `-1`.
   `machine.load.cpu` and `machine.load.memory` limit the use, and `machine.load.pressure.cpu`,
   `machine.load.pressure.memory` and `machine.load.pressure.io` how much work waits for the processor, the memory and
   the disk, on Linux. `machine.load.down` and `machine.load.up` say how long before the number moves.

   ```sh
   satelle setting machine.load.cpu=70 machine.load.memory=10 machine.load.down=1m machine.load.up=3m --machine nuc "I work at it too"
   ```

   Once one key of `machine.load` is set, the usual limits no longer hold, so set all that you want together. The two
   tables do not go together. See [How many items a machine takes](SUBSTRATE.md#how-many-items-a-machine-takes).
3. **Give way where somebody works.** On Linux what a factory starts gives way to your other programs from the start, and
   `satelle service install --give-way on` turns that on again where it was turned off. It does not reach containers
   that Docker starts: only the limits above keep those down. See
   [A machine that you also work at](RUN.md#a-machine-that-you-also-work-at).
4. **Several factories on one machine.** The service shares the places of the machine among its factories. How many there
   are is for the user of the machine to say, in `~/.config/satelle/machine.toml`:

   ```toml
   items = 4

   [load]
   cpu = 85
   memory = 10
   down = "1m"
   up = "3m"
   ```

   Without the file the factory that allows the most decides for all. See
   [Several factories on one machine](SUBSTRATE.md#several-factories-on-one-machine).
5. **Which step goes to which machine.** A remote has labels, `remotes.NAME.labels`, and so can a machine that joined by
   itself, `machines.NAME.labels`. A step or a gate names the ones that it needs, `steps.NAME.labels` or
   `gates.NAME.labels`. `steps.NAME.label_wait` says after how long it may go to any other machine. A step that names none
   goes to every machine: no label of a machine keeps other work away from it. See
   [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to).

## How a busy machine shows

| Sign | Where to look first | It is busy and not broken when |
|---|---|---|
| Tests that fail only now and then | `satelle log ID`: did the check pass and fail for the same revision? `satelle log ID --json` names the revision of each run. | other checks ran at that time, and it passes when nothing runs beside it. Of 532 tested revisions in the factory above, 15 had both results. |
| Checks that run out of time | `satelle log ID`: the reason says `the limit of 20m ran out`. Compare it with `gates.NAME.limit` or `steps.NAME.limit`, and with how long the check took before. | the same check is well within its limit when it runs alone. |
| Memory moved to disk, and everything slow | `satelle status` on that machine: `free memory`, `memory pressure` and `io pressure` under `load`. For another machine, open its row on the page Status, at Load. | the pressure falls when fewer items run. Lower `max_stories` there, or raise `machine.load.memory`. |
| `address already in use` | `satelle log ID`: the reason of the check names the port. Then see what else ran on that machine. | it passes when it runs again. The test asks for a fixed port, or lost a race for one: see the next part. Of 99 test checks that did not pass in the factory above, 4 said this. |
| Work that is ready does not start | `satelle status`: the row of each machine says how many items it takes, of how many, and why. | the reason is a limit of the load. With `machine.room_after` set, the page Active says "short of room". |

It is broken and not busy when it also fails with nothing beside it, when `satelle status` lists something under
"machines lack", or when `satelle doctor` names a fault. More room does not help then.

A longer limit hides a busy machine and does not mend it. First let fewer items run there, and then look at the limit.

## What factories and stories share

The files of each story are in a worktree of their own. The machine is not divided. Apart from the load, all stories of
all factories on it share:

- the TCP ports. This is what they run into first.
- the Docker daemon, with the names of its containers, networks and images.
- the temporary folder, and the caches of the build tools.
- the programs, settings and sign-ins of the user that they run as.

So tests have to keep out of each other's way:

- **A server takes a free port itself.** The test tells it to listen on port 0. The system gives it a free one, the server
  prints which, and the test reads that. A test that looks for a free port first and hands it to the server can lose it
  in between.
- **A container gets a port below the range that the system gives out by itself.** Docker needs the number beforehand. On
  Linux the range begins with the first number in `/proc/sys/net/ipv4/ip_local_port_range`, often 32768. A port below it is
  not given to a server that asked for any. Another test may still take it first: when Docker says that it is taken, try
  another one, a few times and not for ever.
- **Names are made anew for each run**, for containers, databases and folders. What a test starts, it ends.

## What a remote is

To Satelle a remote is three scripts that you bring: one that checks whether a machine is there, one that starts it and
one that stops it. Satelle runs them, reads their exit codes, and gives work to the machine that joins. It has no hosting
of its own and no say over yours: what the machine is, where it stands and what it costs are between you and your scripts.
[remotes.toml](SUBSTRATE.md#remotestoml) has all keys, and [Remotes](SUBSTRATE.md#remotes) what the scripts are given.

This example is a Linux machine that you reach with `ssh box`. It needs no provider and no store of secrets: without
`remotes.NAME.key` Satelle gives `start` a pass that is good once.

`.satelle/remotes.toml`:

```toml
[remotes.box]
check = "box-check"
start = "box-start"
stop = "box-stop"
labels = ["heavy"]
limit = 1
after = "2m"
idle = "10m"
life = "8h"
silent = "15m"
every = "1m"
script_time = "5m"
tries = 3
```

`.satelle/scripts/box-start`:

```sh
#!/bin/sh
set -eu
printf '%s\n' "$SATELLE_AGENT_SIGNIN_PASS" | ssh box "
	set -eu
	mkdir -p satelle/$SATELLE_REMOTE
	cd satelle/$SATELLE_REMOTE
	if [ -s pid ] && kill -0 \$(cat pid) 2> /dev/null; then exit 0; fi
	export SATELLE_REMOTE='$SATELLE_REMOTE' SATELLE_SERVER='$SATELLE_SERVER'
	export SATELLE_FACTORY_URL='$SATELLE_FACTORY_URL' SATELLE_FACTORY=\$PWD/factory
	exec 3<&0
	nohup satelle worker --start <&3 > log 2>&1 &
	echo \$! > pid
"
```

`.satelle/scripts/box-check`:

```sh
#!/bin/sh
ssh box "[ -s satelle/$SATELLE_REMOTE/pid ] && kill -0 \$(cat satelle/$SATELLE_REMOTE/pid)"
code=$?
[ "$code" -ne 255 ] || exit 75
exit "$code"
```

`.satelle/scripts/box-stop`:

```sh
#!/bin/sh
ssh box "
	cd satelle/$SATELLE_REMOTE 2> /dev/null || exit 0
	if [ -s pid ]; then
		pid=\$(cat pid)
		kill \$pid 2> /dev/null
		while kill -0 \$pid 2> /dev/null; do sleep 1; done
	fi
	cd .. && rm -rf $SATELLE_REMOTE
" || exit 75
```

Here `limit` is the most machines that there may be at once, and one is there. A commit that changes it counts from its
apply. To have fewer for a while, set the running setting `remotes.NAME.limit`, which cannot be above it.

Make the scripts executable, commit and apply them. Then one can be started:

```sh
satelle remote start box
```

- The pass goes over the standard input alone. It is in no argument and no file on that machine, where others could
  read it.
- `box-start` leaves a worker that already runs as it is, so a second start makes no second one.
- When ssh fails, `box-check` and `box-stop` end with 75: it cannot be told, and Satelle tries again.
- Each worker has a folder of its own there, `satelle/ID`, with its log. `box-stop` takes it away with all that is in it.
- That machine needs `satelle` and git where `ssh box` finds programs, and access of its own to the git remotes.
  `ssh box` must work without a question. Use a user of its own there, with nothing else to lose.
- The worker must outlive the ssh session that started it. An administrator allows that once with
  `sudo loginctl enable-linger NAME`, where NAME is that user.
- A step with an agent also needs that agent, or its fallback, signed in there. Without them the
  machine is given no such step. With the label `heavy` it takes the steps and gates that name it, and also those that
  name none. A step that it can never do names a label that it does not carry.
- A machine that is switched off between uses is switched on by a command of yours before the ssh line in `box-start`, and
  off after it in `box-stop`.
