# Story shape
A story is one behaviour, written as BDD (kinds/story.toml). Its Description names who wants it, what and why:
As a <role>, I want <one capability>, so that <the outcome>. Its Acceptance criteria are numbered Given/When/Then
scenarios that together meet that behaviour, no narrower and no wider; each is one requirement a wired gate can
judge. The ledger addresses them AC1, AC2, ... in order: a plan names the test for each, and a finding or a
failing test cites the criterion it concerns. Give one category and the tags that apply; say what is out of scope.
Raise work with satelle story template, fill it in, then satelle story new; the ledger mints the ID and writes it
back. Acceptance is frozen once raised: supersede a malformed or wrong story instead of changing it.
