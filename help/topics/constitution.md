Constitution: each repository's order-zero context, read from the applied policy and given to every session.

WHAT IT IS

A short Markdown file that tells an agent what the repository is and is not, its domain, its boundaries with
its neighbours (what belongs here and what elsewhere) and the standing rules an agent there keeps, each in a line
or two, naming principles for the detail. It names no station, gate, command or role: what must happen and what
is checked is the workflow's. It is substrate: Satelle ships none, never interprets it, delivers it and lets
judges cite it (rubric id contradicts-constitution). The distinction it exists to carry: Satelle is the kernel;
workflows, gates, skills, principles and the constitution are substrate.

WHERE IT LIVES

Only in the control repository, never in a member (members carry no process):

- .satelle/constitution.md is the factory's.
- .satelle/members/<member>/constitution.md is a member's. It adds to the factory's and cannot drop it.
- A single-repository factory has only the first; member self is the control repository, so --member self is the
  factory's.

Format: Markdown with optional TOML front matter between +++ lines, keys title and summary only. Without front
matter, or without a title in it, the first heading is the title.

~~~markdown
+++
title = "satelle-2"
summary = "The Satelle kernel: mechanism that runs any process."
+++
# satelle-2

satelle-2 is the kernel, not the process: workflows, gates and skills are substrate under .satelle/.
- Never compile this factory's process into the binary (principle mechanism-vs-substrate).
~~~

HOW IT REACHES SESSIONS

Always from the applied policy revision, read with git show, never from the working tree: an edit that is not
applied is inert. A session receives the factory's, then its member's (the item's member for a driven session,
the checkout's for an interactive one). Every driven prompt carries it in one Constitution section, before the
principles and the skill: the performer's, and the cold prompt of every judge and reviewer-approver, recorded with
the verdict, so a reviewer judges against what the author worked under. The kernel's own principles (BDD, Jidoka,
Kaizen, Kaikaku) follow the constitution in every session context under an applied policy, with or without a
constitution or a principles directory: the performer's, every judge's, reviewer-approver's and assessor's, a
recovery session's and the SessionStart hook's. They come before the factory's principles; a factory principle of
the same name is added after the kernel's, never in its place, and satelle validate says so. The start-fit check
counts them in what every start carries. A story never receives another member's constitution. Interactive sessions get the same section from the SessionStart hook, after Satelle's own lines,
and again after compaction (satelle help hooks); satelle context in a story worktree prints the station context
with it, as the driven prompt carries it. satelle constitution [--member M] prints exactly that composed text, each
part under a heading naming its file; with no --member, the factory's only. A joined checkout uploads the
constitution files with the TOML declarations at policy apply, so the hub checks them as a local validate does.

The last line satelle constitution prints states the composed text's size in bytes and how many
constitution-overlap advisories the member's constitution draws.

HOW IT CHANGES

Only through a process item on the substrate workflow, like every file under .satelle/ (satelle help kaikaku):
propose, validate, review, land, apply. Because it frames every agent, a change to it deserves a second reviewer
of another model family. An owner ruling that sets a standing rule goes in the constitution when it bounds the
repository, in a principle when it explains one topic.

DIAGNOSTICS

satelle validate (and policy apply, locally and at the hub) errors, naming file, consequence and repair, on:

- a constitution that is a symlink, a directory or under a symlinked member directory;
- .satelle/members/<name>/constitution.md where <name> is not a declared member, or is self;
- a constitution above 8 KB (8192 bytes);
- front matter with a key other than title and summary, invalid TOML, or no closing +++ line.

It advises (accept with satelle advisory accept KEY --why REASON):

- no-constitution: the policy declares workflows and has no .satelle/constitution.md;
- long-constitution: a constitution above 4 KB (it is in every prompt);
- constitution-overlap: a bullet or sentence of a member's constitution repeats one of the factory's (remove it
  from the member's: a session receives both), or one of another member's (it belongs in the factory's). Lines
  are compared lower-cased with whitespace and punctuation collapsed; headings, fenced code, front matter and
  lines under 40 characters are not. The advisory names both files, both lines and the text.

The two levels are a strict split: the factory's owns the process and the rulings that span members; a member's
says only what that repository is and is not, its own invariants and what to read first.
