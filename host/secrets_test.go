package host

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestEveryFormOfASecretIsHidden(t *testing.T) {
	t.Setenv("TRIAL_PASSWORD", "one\"two<three")
	t.Setenv("TRIAL_Api_Key", "first line of it\nsecond \"line\" of it\nend")
	t.Setenv("TRIAL_SECRET", "short")
	t.Setenv("TRIAL_COLOUR", "aquamarine")
	for text, want := range map[string]string{
		"a one\"two<three b":             "a [hidden] b",
		`a one\"two\u003cthree b`:        "a [hidden] b",
		"x second \"line\" of it":        "x [hidden]",
		`x second \"line\" of it`:        "x [hidden]",
		`first line of it\nsecond line`:  `[hidden]\nsecond line`,
		"a short stay in aquamarine end": "a short stay in aquamarine end",
	} {
		if got := veil(text); got != want {
			t.Errorf("%q became %q and not %q", text, got, want)
		}
	}
	if Veiled(nil) != nil || Veiled(errors.New("x first line of it")).Error() != "x [hidden]" {
		t.Error("an error is not veiled")
	}
}

func TestAPromptHoldsNoSecret(t *testing.T) {
	w := newTrial(t)
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	r := w.ask(t.Context(), Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, session{id: "s", dir: w.child, prompt: "use s3cret-value-1234\n"}, nil)
	if got := read(t, w.sessionDir("s"), "prompt.md"); r.Verdict != engine.Passed || got != "use [hidden]\n" {
		t.Fatalf("%+v was told %q", r, got)
	}
}

func TestNoSecretReachesAStoryADiffOrTheDoctor(t *testing.T) {
	w := newTrial(t)
	w.apply()
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	file := filepath.Join(t.TempDir(), "story.toml")
	write(t, file, "title = \"a\"\ntext = \"b\"\nrepository = \"child\"\ntags = [\"note:s3cret-value-1234\"]\n")
	id, err := w.NewStory(t.Context(), file, ann)
	must(t, err)
	if it, _ := w.item(id); it.Tags[0] != "note:[hidden]" {
		t.Errorf("the ledger holds %v", it.Tags)
	}
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Text: "s3cret-value-1234", Repository: "child"}, ann))
	p, err := w.made(t.Context(), "sto_1")
	must(t, err)
	write(t, filepath.Join(p.dir, "parts/new"), "s3cret-value-1234\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "A secret")
	a := engine.Action{Item: "sto_1", Session: "cold", Revision: w.revision("sto_1"), Source: git(t, w.Root, "rev-parse", "HEAD")}
	s, err := w.setting(t.Context(), a)
	must(t, err)
	_, err = w.clean(t.Context(), a, s, &session{id: "cold"}, nil)
	must(t, err)
	d := &doctor{}
	d.found("agent", errors.New("no sign-in with s3cret-value-1234"), "")
	for what, text := range map[string]string{
		"the story": read(t, w.runtime("stories"), "sto_1.txt"),
		"the diff":  read(t, w.sessionDir("cold"), "change/change.diff"),
		"doctor":    d.findings[0].Fault,
	} {
		if strings.Contains(text, "s3cret") || !strings.Contains(text, "[hidden]") {
			t.Errorf("%s holds %q", what, text)
		}
	}
}

func TestASecretIsHiddenBeforeTheOutputOfACommandIsCut(t *testing.T) {
	w := newTrial(t)
	w.edit("scripts/pr", "point pr-before", "printf '%s' \"$TRIAL_PRINTED\"; exit 1")
	git(t, w.Root, "commit", "--quiet", "-am", "Print and fail")
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a", Repository: "child"}, ann))
	source, err := w.source()
	must(t, err)
	t.Setenv("TRIAL_TOKEN", "tok_0123456789abcdef")
	t.Setenv("TRIAL_SECRET", "aaaa\nbbbb\ncccc")
	for name, x := range map[string]struct{ printed, want string }{
		"in a long line":     {strings.Repeat("x", 10) + "tok_0123456789abcdef" + strings.Repeat("y", 3990), "[hidden]" + strings.Repeat("y", 3990)},
		"over several lines": {"aaaa\nbbbb\ncccc" + strings.Repeat("\nz", 38), "[hidden]" + strings.Repeat("\nz", 38)},
	} {
		t.Setenv("TRIAL_PRINTED", x.printed)
		r := w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindCommand, Command: "pr", Source: source, Revision: w.revision("sto_1")})
		if r.Verdict != engine.Failed || !strings.HasSuffix(r.Reason, x.want) {
			t.Errorf("%s: %s with the reason %q", name, r.Verdict, r.Reason)
		}
	}
}
