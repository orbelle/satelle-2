package hosttest

import (
	"path/filepath"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const RoleList = "[can_run.roles]\norchestrator = []\ntester = []\nworker = [\"small\"]\n"

func WorkOf(id, workflow string) map[string]engine.Action {
	step := engine.Action{Item: id, Workflow: workflow, Step: "first", Kind: engine.KindCommand}
	gate, check := step, step
	gate.Gate, check.Gate, check.Kind = "seen", "asked", engine.KindCheck
	lightStep, lightGate, ask := step, gate, check
	lightStep.NoPlace, lightGate.NoPlace, ask.NoPlace, ask.Kind = true, true, true, engine.KindAsk
	return map[string]engine.Action{"a step": step, "a gate": gate, "a look for an answer": check, "the script ask": ask, "a step without a place": lightStep, "a gate without a place": lightGate}
}

func (w *Trial) AppliedByAnEarlierRelease(name, text string) {
	w.T.Helper()
	var set engine.Set
	w.Book.View(func(applied engine.Applied, _ engine.State) { set = *applied.Sets[applied.Current] })
	Write(w.T, filepath.Join(w.Root, factory.Folder, name), text)
	Git(w.T, w.Root, "commit", "--quiet", "--all", "-m", "An earlier form")
	set.Source = Git(w.T, w.Root, "rev-parse", "HEAD")
	_, err := w.Book.Apply(&set, Ann)
	Must(w.T, err)
}
