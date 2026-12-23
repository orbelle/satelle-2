---
title: satelle-server moves under satelle-factory
date: 2026-11-29
summary: On 2026-11-28 and 29 satelle-server's process, ledger and GitHub binding moved into satelle-factory, a control repository.
---

> This post was written about version 1 of Satelle.

On 2026-11-28 and 2026-11-29 (UTC, the time the factory's ledger records) satelle-server moved under satelle-factory. satelle-server is the code behind satelle.dev. satelle-factory is a control repository: it holds satelle-server's process, its ledger and its GitHub binding, and satelle-server holds only its code. This post records how the move went, with the stories and files that show each step.

## A repository that holds the process

satelle-factory registers satelle-server as a target in `.satelle/repos.toml`. On 2026-11-28 story `sto_ec2ef788` copied satelle-server's own `.satelle` into the factory as a part, `.satelle/repos/satelle-server/`: its `workflows/`, `skills/`, `principles/`, `constitution.md` and `agents.toml`. The factory has its own satelle.dev project, so every story about satelle-server is recorded on the factory's ledger, which `satelle story list` in satelle-factory prints, not in satelle-server.

## The pilot

The plan for the move is the pilot story `satelle/sto_200d1f02` in the satelle repository. Its first real test was `sto_badd6415`, which made `/docs` serve a docs page. On 2026-11-28 it was driven from the factory through every gate of the part's workflow, and it shipped as satelle-server 1.0.39 (release pull request #98).

## satelle-server without a .satelle

With the pilot through, story `sto_6c7a8825` removed satelle-server's own `.satelle` and its harness wiring on 2026-11-28, and shipped as 1.0.40. From then on, the process for satelle-server lives only in the factory part.

## Running from the factory

Four more satelle-server stories then ran from the factory: `sto_7eafeaf4` shipped as 1.0.41 on 2026-11-28, and `sto_77923084`, `sto_3c5f6a8d` and `sto_ba94617f` shipped as 1.0.42, 1.0.43 and 1.0.44 on 2026-11-29. Their plans, gates, the satelle GitHub app's reviews on their pull requests and their release runs were all driven from the factory. `git log --oneline --grep 'chore(release)'` in satelle-server lists the release commits.

Fixing the process along the way was factory work too. Each fix is a substrate story in the factory's history, such as `sto_3c186fe3` on 2026-11-28 (the part's checks run against the target checkout) and `sto_f4aa2465` on 2026-11-29 (a release runs as a script with no agent).

## See for yourself

`satelle story list` in satelle-factory lists the ledger. `satelle workflow show satelle-server/delivery` lists the states and gates a satelle-server story walks. `git log --oneline -- .satelle/repos/satelle-server/` in satelle-factory shows every change to the part, each named by its story.

The next post, `a-factory-is-a-repository.md`, covers why the factory is a repository and not a service.
