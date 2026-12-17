package policy

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const limitAgent = "[agents.big]\nharness = 'claude'\nfamily = 'anthropic'\nlaunch = ['claude', '{prompt}']\n"

func TestAC1NonIntegerByteLimitIsAnErrorNamingTheFileTheAgentAndTheRepair(t *testing.T) {
	for value, key := range map[string]string{"1.5": "max_arg_bytes", "'lots'": "max_prompt_bytes", "true": "max_arg_bytes"} {
		_, err := LoadFiles(map[string][]byte{"satelle.toml": []byte(twoMembers), "agents.toml": []byte(limitAgent + key + " = " + value + "\n")}, "")
		d := diagnosticFor(t, err)
		if d.File != ".satelle/agents.toml" || d.Location != "agents.big."+key || !strings.Contains(d.Message, "agent big") ||
			!strings.Contains(d.Suggestion, "positive whole number of bytes") {
			t.Fatalf("%s = %s: %+v", key, value, d)
		}
	}
	p, err := LoadFiles(map[string][]byte{"satelle.toml": []byte(twoMembers),
		"agents.toml": []byte(limitAgent + "max_arg_bytes = 4096\nmax_prompt_bytes = 300000\n")}, "")
	if err != nil {
		t.Fatal(err)
	}
	a := p.Agents["big"]
	if a.ArgLimit().Bytes != 4096 || *a.MaxPromptBytes != 300000 {
		t.Fatalf("declared limits: %+v", a)
	}
	p, err = LoadFiles(map[string][]byte{"satelle.toml": []byte(twoMembers), "agents.toml": []byte(limitAgent + "max_arg_bytes = 0\n")}, "")
	if err != nil {
		t.Fatal(err)
	}
	if ds := p.Diagnose(nil); !strings.Contains(ds.Errors().Error(), "agents.big.max_arg_bytes") {
		t.Fatalf("zero is accepted: %v", ds)
	}
}

func TestAC7ValidateChecksTheConstitutionAgainstTheAgentsThatReceiveIt(t *testing.T) {
	files := map[string]string{
		"satelle.toml":                      twoMembers + "default_workflow = 'box'\n",
		"workflows/box.toml":                "name='box'\nkind='story'\nprefix='sto'\nversion=1\nstart='code'\n[stations.code]\ntask='code'\nskill='coder'\nworktree=true\nnext='done'\n[stations.done]\nterminal=true\n",
		"agents.toml":                       "[agents.small]\nharness='claude'\nfamily='anthropic'\nsuited_to=['code']\nlaunch=['claude','{prompt}']\nmax_prompt_bytes = 1000\n",
		"skills/coder.md":                   "+++\nprinciples = ['small']\n+++\nWrite the test first.\n",
		"principles/small.md":               strings.Repeat("p", 400),
		"constitution.md":                   "# Factory\n" + strings.Repeat("f", 300),
		"members/satelle-2/constitution.md": "# Member\n" + strings.Repeat("m", 300),
	}
	repo, rev := policyRepo(t, files)
	for _, at := range []string{rev, ""} {
		_, ds, _ := Validate(repo, at, nil)
		var found *kernel.Diagnostic
		for _, d := range ds.Errors() {
			if d.Location == "agents.small.max_prompt_bytes" {
				found = &d
			}
		}
		if found == nil || found.File != ".satelle/members/satelle-2/constitution.md" || !strings.Contains(found.Message, "agent small") ||
			!strings.Contains(found.Message, "coder") {
			t.Fatalf("at %q: %v", at, ds)
		}
	}
}
