---
title: Why a factory is a repository
date: 2026-11-29
summary: satelle-factory is a git repository, not a service: its process is versioned, reviewed and released like code, and it moves with git.
---

> This post was written about version 1 of Satelle.

The previous post told how satelle-server moved under satelle-factory on 2026-11-28 and 2026-11-29 (UTC). This one is about why the factory is a git repository and not a third-party service.

## The process is code

The factory's process is files: `.satelle/workflows/`, `.satelle/skills/`, `.satelle/principles/` and `.satelle/agents.toml`, with satelle-server's own part under `.satelle/repos/satelle-server/`. It is versioned like code, so `git log -- .satelle/` in satelle-factory shows every change to how satelle-server is built, when it landed and why.

## Changed through the same gates

A change to the process goes through a story, like a change to the product. In the factory it is a substrate story, and it passes the reviewers and checks `satelle workflow show substrate` lists before it lands. `git log --oneline --grep '(substrate)'` in satelle-factory lists each one, named by its story.

The process can have its own tests too. On 2026-11-28 story `sto_0036d104` changed four of the part's check lines and passed every substrate gate, but it broke two of satelle-server's tests. `sto_4cad01f7` fixed them. Story `sto_ecaa2ff0` then added the `target-tests` gate to `.satelle/workflows/substrate.toml`, with its rubric in `.satelle/skills/satelle-factory-target-tests-check.md`: a change to the part now runs satelle-server's `go test ./tests/deploy` before it lands.

## Readable and forkable

Each gate runs a skill, and each skill is a file: the factory's under `.satelle/skills/`, satelle-server's under `.satelle/repos/satelle-server/skills/`. The code review a satelle-server change faces is `.satelle/repos/satelle-server/skills/satelle-code-ac-review.md`, so anyone with the repository can read what a reviewer is asked to judge, and `satelle workflow show satelle-server/delivery` prints the route and each gate's skill. A team that wants a different process can fork the repository and change it, without asking a vendor.

## Your machines, your models

The factory runs on the operator's own machines. The agents that plan, code and review are named in `.satelle/agents.toml` and, for satelle-server, `.satelle/repos/satelle-server/agents.toml`, and run on the operator's own choice of models. When a model runs out of quota, its replacement is a `fallback` line in `.satelle/agents.toml`, changed through a story.

## It moves with git

A service holds your process on its servers. A repository holds it wherever you clone it. The factory's process, its history and its part for satelle-server move with `git clone`, and nothing about them depends on a vendor staying in business.

*To be continued.*
