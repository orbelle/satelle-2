# What this factory is for

FILL IN: what this factory makes, for whom, and what matters most in it.

# What the owner says is to hold

What the owner says is to hold from now on is raised as a story at once, before the work goes on. What is only said in a chat is gone with it.

- The command is `satelle story new FILE`. It prints the ID of the story, and the owner is told that ID.
- FILE is a TOML file outside of the repository. Its keys are `title`, `text`, `category` and `repository`, the name under `repositories` in `.satelle/satelle.toml`.
- The text has the words of the owner as they were said, with the date, and ends with criteria, `- AC1:`, `- AC2:`, each of which can be shown.
- A rule for how the factory works changes `.satelle`, and its category is `substrate`. Any other has the category `feature` or `bug`.
- What an open story already asks for is not raised again. The owner is told the ID of that one.
