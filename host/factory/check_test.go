package factory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestANamedCheckThatCannotWorkIsRefused(t *testing.T) {
	testutil.Beside(t)
	const table, runs = "[checks.\"a database\"]\n", "[checks.\"a database\"]\nscript = \"small\"\n"
	const at = "satelle.toml: checks.\"a database\""
	for name, c := range map[string]struct {
		checks, want string
		applied      bool
	}{
		"no script":                      {table + "gates = [\"seen\"]\n", at + ".script is missing", false},
		"a script that is not there":     {table + "script = \"gone\"\n", at + ` names script "gone", and scripts/ does not hold it`, true},
		"a script that cannot run":       {table + "script = \"plain\"\n", at + ` names script "plain", which is not executable`, true},
		"an unknown workflow":            {runs + "steps = { big = [\"first\"] }\n", at + ` names workflow "big", and workflows/ does not hold it`, false},
		"an unknown step":                {runs + "steps = { small = [\"frist\"] }\n", at + ` names step "frist", and workflow small does not hold it`, true},
		"an unknown gate":                {runs + "gates = [\"sene\"]\n", at + ` names gate "sene", and the factory does not hold it`, true},
		"an unknown repository":          {runs + "gates = [\"seen\"]\nrepositories = [\"shop\"]\n", at + ` names repository "shop", and satelle.toml does not hold it`, true},
		"no workflow in steps":           {runs + "steps = {}\n", at + ".steps is empty", false},
		"no step of a workflow":          {runs + "steps = { small = [] }\n", at + ".steps.small is empty", false},
		"no gate in gates":               {runs + "gates = []\n", at + ".gates is empty", false},
		"an empty name":                  {runs + "gates = [\"\"]\n", at + ".gates holds an empty name", false},
		"no repository in repositories":  {runs + "gates = [\"seen\"]\nrepositories = []\n", at + ".repositories is empty", false},
		"repositories of no work":        {runs + "repositories = [\"child\"]\n", at + ".repositories limits the steps and gates that need the check, and it names none", false},
		"a name like that of an agent":   {"[checks.\"agent coder\"]\nscript = \"small\"\n", `satelle.toml: checks."agent coder" has a name that begins with "agent "`, false},
		"a blank name":                   {"[checks.\" \"]\nscript = \"small\"\n", `satelle.toml: checks." " has a name that is blank`, false},
		"a time without a script for it": {"", "satelle.toml: machine.check_time is 1m", false},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.Edit(factory.ConfigFile, "[machine]\n", c.checks+"[machine]\ncheck_time = \"1m\"\n")
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), "[gates.seen]\ncommand = \"small\"\n"+hosttest.OnlyRule)
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "plain"), "#!/bin/sh\n")
			_, err := factory.Check(w.Root)
			hosttest.Holds(t, err, c.want)
			if !c.applied {
				return
			}
			hosttest.Git(t, w.Root, "add", "--all")
			hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Name a check")
			_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
			hosttest.Holds(t, err, c.want)
		})
	}
	w := hosttest.NewSmall(t)
	w.NamesChecks(runs+"[checks.\"a scanner of ours\"]\nscript = \"small\"\nsteps = { small = [\"first\"] }\nrepositories = [\"child\"]\n", "check_time = \"1m\"\n", nil)
}

func TestACheckScriptThatIsNotThereIsRefused(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\ncheck = \"fit\"\n")
	refused := func(want string) {
		t.Helper()
		hosttest.Git(t, w.Root, "add", "--all")
		hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Name a check")
		_, err := w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
		hosttest.Holds(t, err, want)
	}
	refused(`satelle.toml: machine.check names script "fit", and scripts/ does not hold it`)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "fit"), "#!/bin/sh\n")
	hosttest.Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts", "fit"), 0o644))
	refused(`satelle.toml: machine.check names script "fit", which is not executable`)
}
