package hosttest

import (
	"fmt"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) ReviewedByCoder(machines string) {
	w.T.Helper()
	files := ApartFlow(`"left", "right", "usual"`)
	files["workflows/gates.toml"] = ""
	for _, name := range []string{"left", "right", "usual"} {
		files["workflows/gates.toml"] += fmt.Sprintf("[gates.%s]\nreview = \"do\"\nagents = [\"coder\"]\napart = %t\n", name, name != "usual")
	}
	files["skills/do.md"] = "Do it.\n"
	files[factory.AgentsFile] = Coder + "fallback = \"spare\"\nat_once = 2\n[agents.spare]\nprogram = \"claude\"\nmodel = \"spare\"\nfamily = \"two\"\nlimit = \"5m\"\n"
	files[factory.MachinesFile] = "max_stories = 9\n" + machines
	w.Put(files)
}
