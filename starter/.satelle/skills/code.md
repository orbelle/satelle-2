# Build the story

What a gate or a review said last is under Evidence, and is answered first.

- `step-update` is run before anything is changed. It takes in what has landed. When it names files that conflict, they are settled so that both sides hold.
- The change is the simplest one that meets every criterion, and nothing beyond the story.
- A test shows each criterion. It fails without the change.
- `step-test` passes at the end.
- A fault outside the story is named in the reason, with its file, and nothing is built around it.
- Nothing in `.satelle` is changed. Satelle commits the work.

The verdict is passed when every criterion is met and `step-test` passes, and its reason says what shows each criterion. Otherwise it is failed, and the reason says why.
