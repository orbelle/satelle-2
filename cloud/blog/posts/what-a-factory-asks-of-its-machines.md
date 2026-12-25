---
title: What a factory asks of the machines it runs on
date: 2026-12-25
summary: We ran one software factory on one machine, then two, then three. This is what ran short first, what helped, what did not, and what we blamed by mistake.
---

A software factory runs on real machines. Agents write the code, but builds, tests, browsers and databases check it, and those need processors, memory and disk.

This is what we saw in about ten days of December 2026 with one factory, on machines of our own. Satelle and our process changed all the while, so few of the comparisons are clean. The figures come from the factory's record of its work, or were measured on the machines. They promise nothing about yours.

A *story* below is one change on its way through the factory.

## One machine: the queue came first

We began in mid-December on a machine with 16 processor threads. It ran one test check at a time, so that checks would not get in each other's way.

That turn was the first limit. From 16 to 18 December, 290 test checks had to wait for it. From the start of the wait to the result took 14.8 minutes in the median. One in ten took more than an hour. Together it came to 107 hours.

Some of the work proved nothing new. On 17 December five copies of the whole test suite ran at once: one from the check, two from reviewing agents, one from a coding agent and one with a database. The load average was 14 to 16, 13 GB of swap was in use, and about a quarter of process time went on waiting for the disk.

## What we tried on it

**Testing less, less often, helped.** A story now tests what it changed, and the whole suite runs once for a release. On 19 and 20 December a test check ran for 1.2 minutes in the median, and took 5.1 minutes from the start of the wait to the result. More had changed by then, so we cannot say how much of the gain came from this.

**One build cache for every checkout helped in part.** Building the tests in a second checkout went from 23.0 to 8.3 seconds, and wrote 7 KB to the cache instead of 128 MB. The whole suite did not get faster, because most of its time goes on running the tests.

**Temporary files in memory moved the problem.** One run of the integration tests wrote 21.3 MB to disk instead of 560 MB. It took 262 seconds against 177, but another run was going beside it, so the times do not compare. Five days later we put the files back on disk, so that tests would not fill the memory. Side by side, the tests took 46 and 43 seconds with the files on disk, and 43 and 40 with them in memory.

## Two machines: a fixed number did not fit

By 19 December a second machine had joined, with 8 threads. Each took up to three stories.

That was too many for both. On 20 December the larger one was at a load of 36 to 43, and 34.6% of the time some work was waiting for a processor. The smaller one was at 15 to 24, and its calls to the server ran out of time four times in an hour. The disk was not the limit that day.

Then we looked for the right number. In less than a day we went from three stories to two, three, four and six. On 23 December we stopped guessing: each machine now takes fewer stories while it is busy, and the fixed number, 12, is only a ceiling.

Later the disk did count. This is one of our long checks over about a day, sorted by what the record said about the machine at the time:

| Machine | What was above its limit | Median time | Ran out of time |
|---|---|---|---|
| 8 threads | processors | 12 min | 4 of 27 |
| 8 threads | nothing | 6.0 min | 0 of 20 |
| 16 threads | disk | 14.7 min | 7 of 38 |
| 16 threads | nothing | 5.5 min | 0 of 32 |

Slow checks and busy machines go together here. That does not prove a cause.

On the smaller machine, a story's test check took 191 seconds in the median with about no other test check beside it, and 611 with three or more. The number of stories that machine took changed 796 times in three days, 748 of them because of the load.

Satelle's own service was a cost too. In a test with nothing to do it used 5.60% of one processor, and 1.50% after we mended it. With ten items at work it went from 19.55% to 2.81%.

## Three machines, and some only when needed

A third machine was added to the settings on 24 December. We have not measured what it brought.

That day we also set up two kinds of machine that start when they are needed: a rented one, and a container on a machine of our own, at most one of each. No step of our process asks for either yet, so none starts by itself. Whether they help is not known.

On 25 December a stricter limit on waiting for the processor came into force. What that brings is not known yet.

## What we blamed by mistake

**The story, when the check was waiting for itself.** A check ran out of time and the story was sent back for it. But the check held the only turn for tests, and one of the tests inside it was waiting for that same turn. The limit of 10 minutes ended it. We did not record how busy the machine was, but more processors would not have helped. Those tests now have a turn of their own, and a wait that goes on too long ends and says why.

**The story, when its neighbours were slow.** Stories were taken out of a release because the test suite passed its limit of 25 minutes. Other stories were testing on the same machine at the time.

**The limit, when too much ran at once.** The limit of one check looked too short, so we raised it from 5 minutes to 20. Then three of them started together took 20.1, 20.5 and 21.9 minutes, and all three ran out. Now they take turns, and the wait does not count against the limit. The same trial took 9.9, 24.7 and 31.3 minutes with the wait, of which 9.9, 14.8 and 6.6 were the checks' own. None ran out. But the last one finished later than before.

**The build, when the machine was slow.** A new build of Satelle was taken back as a bad one. The machine was so busy that the build could not show within two minutes that it worked. The same build ran well elsewhere.

"Out of time" says that something took too long. It does not say why.

## What you can do on your own machines

- **Start with one machine and a low number of stories.**
- **Find out what waits before you buy anything.** It may be the processor, the memory, the disk, or a turn that only one check can have.
- **Run the whole test suite once, not once for each agent.** Let the others test what they changed.
- **Let the load set the number.**
- **Change one thing, then watch it for a day.** We often changed several, so some answers are missing above.
- **When a check runs out of time, run it alone before you raise its limit.** If it is quick alone, look at what ran beside it. If it is still stuck, look at what it waits for.
- **Add a machine when ready work often finds no place.** It does not help work that waits for a person, or for another story.

The settings, the signs of a busy machine and how to measure your own are in [Factories on machines of your own](https://github.com/orbelle/satelle-2/blob/main/docs/MACHINES.md).
