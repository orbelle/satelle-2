package hosttest

import (
	"path/filepath"

	"github.com/orbelle/satelle/v2/host/factory"
)

const HeavyRules = "[gates.whole]\ncommand = \"whole\"\nheavy = true\n[gates.other]\ncommand = \"other\"\nheavy = true\n[gates.light]\ncommand = \"light\"\n" + OnlyRule

func GatedBy(gates string) string {
	return "name = \"small\"\nstart = \"first\"\n[steps.first]\ngates = [[" + gates + "]]\npass = \"last\"\n[steps.last]\nend = true\n"
}

func WithHeavy(gates, machines string) map[string]string {
	files := map[string]string{"workflows/small.toml": GatedBy(gates), "workflows/rules.toml": HeavyRules, factory.MachinesFile: "max_stories = 9\n" + machines}
	for _, name := range []string{"whole", "other", "light"} {
		files["scripts/"+name] = "#!/bin/sh\n"
	}
	return files
}

func (w *Trial) SentStories(ids ...string) {
	w.T.Helper()
	for _, id := range ids {
		w.Story(id, "child")
		Must(w.T, w.Book.Revise(id, w.RevisionOf(id), Ann))
		w.Pushes(id, w.RevisionOf(id).ID)
	}
}

func (fl *Fleet) Begun(name string) func() bool {
	return func() bool { return factory.Exists(filepath.Join(fl.Folder, name)) }
}
