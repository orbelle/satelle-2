package main

import "testing"

func TestAC2AC3CheckAndApplyRefuseALevelInANameAndAWrongLevel(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const model = `model = "coder-model"`
	last := model
	for _, c := range [][2]string{
		{`model = "opus-max"`, `agents.toml: agents.coder.model is "opus-max", which ends in the level max: write model = "opus" with effort = "max"`},
		{model + "\neffort = \"none\"", `agents.toml: agents.coder.effort is "none", and claude takes low, medium, high, xhigh or max`},
	} {
		w.edit("agents.toml", last, c[0])
		w.commit(w.factory, "Another level")
		w.refused(c[1], "check")
		w.refused(c[1], "apply")
		last = c[0]
	}
	w.edit("agents.toml", last, model+"\neffort = \"high\"")
	w.commit(w.factory, "A right level")
	w.ok("check")
	w.ok("apply")
}
