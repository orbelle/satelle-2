package kernel

import (
	"strings"
	"testing"
)

func landPlaceholderErrors(p Process) Diagnostics {
	var out Diagnostics
	for _, d := range p.Diagnose(nil).Errors() {
		if strings.Contains(d.Message, "names placeholder") {
			out = append(out, d)
		}
	}
	return out
}

func substrateLandProcess(land string) Process {
	return Process{
		Repository: Repository{Name: "demo", Members: map[string]Member{"self": {Commands: map[string]string{"land": land}}}},
		Workflows: map[string]Flow{"substrate": {Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "land", Stations: map[string]Station{
			"land":  {Command: "land", Next: "apply"},
			"apply": {Action: "apply", Next: "done"},
			"done":  {Terminal: true}}}},
	}
}

func TestAC4ValidateReportsALandPlaceholderNeitherPathExpands(t *testing.T) {
	for _, land := range []string{
		"sh {scripts}/land.sh {sha} {main} {remote} {base} {item} {branch}",
		"sh {scripts}/land-process.sh",
		`sh land.sh "${SATELLE_ITEM}" "${HOME}"`,
	} {
		if errs := landPlaceholderErrors(substrateLandProcess(land)); len(errs) > 0 {
			t.Fatalf("%q: %v", land, errs)
		}
	}
	errs := landPlaceholderErrors(substrateLandProcess("sh {scripts}/land.sh {sha} {revision}"))
	requireDiagnostics(t, errs, "{revision}", "member self", "members.self.commands.land")
	if len(errs) != 1 {
		t.Fatalf("want only {revision} reported: %v", errs)
	}

	train := postLandProcess(map[string]Station{"rebuild": {Action: "run", Command: "rebuild", Next: "done"}})
	train.Members["app"].Commands["land"] = "sh land.sh {sha} {target}"
	train.Members["app"].Commands["rebuild"] = "make {flavour}"
	requireDiagnostics(t, landPlaceholderErrors(train), "{target}", "{flavour}", "member app")

	if got := UnknownLandPlaceholders("x {sha} {pr} ${pr} {pr}"); len(got) != 1 || got[0] != "{pr}" {
		t.Fatalf("unknown placeholders %v", got)
	}
}
