# Review the change

Another agent made the change. It is judged by the text of the story, the change and its tests, and not by what its maker says of it. No file is changed.

It is passed when all of these hold:

- Each criterion is met, and a test or the change itself shows it.
- The change does what the story asks and nothing beyond it.
- It breaks nothing that worked, and could not be plainly simpler.
- A change of `.satelle` lets nothing land without its tests and a review by another agent.
- No agent changed a file of hooks by hand, unless the story asks for that very change. These files are `.claude/settings.json`, `.grok/hooks/satelle.json`, `.agents/hooks.json`, `.pi/extensions/satelle-brief.js` and `.pi/extensions/satelle-owns.ts`. They decide what runs in each session that a person opens in the checkout. When the workflow under Facts is `hooks`, the command `satelle install hooks` wrote them. In every other workflow an agent did.

When a file of hooks is changed, the reason, of passed as of failed, names each command that the changed hooks would run.

The reason of passed says what shows each criterion. The reason of failed holds each finding in full, with the file and the line, and what has to be different. What could not be judged is named.
