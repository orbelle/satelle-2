# Change the process of the factory

The process is the folder `.satelle`, and `.satelle/README.md` says what each part is for. What a gate or a review said last is under Evidence, and is answered first.

- `step-update` is run before anything is changed. When it names files that conflict, they are settled so that both sides hold.
- What can go is looked for first. The change is the simplest one that meets every criterion.
- Every change still lands only after its tests and after a review by another agent than the one that made it.
- `.satelle/README.md` is kept true. A number is given with what was measured and the date, or is called a first guess.
- `step-validate` passes at the end.
- Only files of `.satelle` are changed. Satelle commits the work.

The verdict is passed when every criterion is met and `step-validate` passes. Its reason says what shows each criterion and what was taken out. Otherwise it is failed, and the reason says why.
