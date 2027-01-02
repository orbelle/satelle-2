package hosttest

import "github.com/orbelle/satelle/v2/engine"

func (w *Trial) WithOwnMemory(amount string) map[string]engine.Action {
	w.T.Helper()
	key := ""
	if amount != "" {
		key = "memory = \"" + amount + "\"\n"
	}
	w.Put(map[string]string{
		"workflows/own.toml": "name = \"own\"\nstart = \"first\"\n[steps.first]\ncommand = \"vet\"\n" + key + "gates = [\"seen\", \"asked\"]\npass = \"last\"\n[steps.last]\nend = true\n" +
			"[gates.seen]\ncommand = \"vet\"\n" + key + "[gates.asked]\nask = \"vet\"\nanswer = \"vet\"\n" + key,
	})
	version := ""
	w.Book.View(func(applied engine.Applied, _ engine.State) { version = applied.Current })
	action := func(kind engine.Kind, gate string) engine.Action {
		return engine.Action{Kind: kind, Command: "vet", Workflow: "own", Version: version, Step: "first", Gate: gate}
	}
	return map[string]engine.Action{"a step": action(engine.KindCommand, ""), "a gate": action(engine.KindCommand, "seen"),
		"a question": action(engine.KindAsk, "asked"), "a look for the answer": action(engine.KindCheck, "asked")}
}
