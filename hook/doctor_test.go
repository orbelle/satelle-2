package hook

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestDoctorHandAllow(t *testing.T) {
	r := newRepo(t)
	o := opts(r)
	o.Policy = testPolicy(map[string]string{"run": "tool {id}"}, map[string]kernel.Station{"one": {Commands: []string{"run"}}})
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	cfg := readCfg(t, r.root)
	perms := cfg["permissions"].(map[string]any)
	perms["allow"] = append(array(perms["allow"]), "Bash(manual *)")
	changed, _ := marshal(cfg)
	if err := os.WriteFile(res.Settings, changed, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Doctor(&out, o, []string{"manual sample"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `argv="manual sample" would-allow: hand rule Bash(manual *)`) {
		t.Fatal(out.String())
	}
	if after, _ := os.ReadFile(res.Settings); !bytes.Equal(after, changed) {
		t.Fatal("doctor edited settings")
	}
}

func TestDoctorDenyWinsAndReportsStaleness(t *testing.T) {
	r := newRepo(t)
	o := opts(r)
	o.Policy = testPolicy(map[string]string{"run": "tool {id}"}, map[string]kernel.Station{"one": {Commands: []string{"run"}}, "two": {Commands: []string{"run"}}})
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	cfg := readCfg(t, r.root)
	perms := cfg["permissions"].(map[string]any)
	perms["deny"] = append(array(perms["deny"]), "Bash(tool *)")
	perms["allow"] = append(array(perms["allow"]), "Bash(tool x)")
	changed, _ := marshal(cfg)
	if err := os.WriteFile(res.Settings, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(res.AutoSettings); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := Doctor(&output, o, nil); err == nil {
		t.Fatal("missed allow/deny conflict")
	}
	for _, want := range []string{"one run", "two run", "argv=\"tool x\" blocked: Bash(tool *)", "deny wins", "overlapping hand allow", "stale or missing inline"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("missing %s: %s", want, output.String())
		}
	}
	if after, _ := os.ReadFile(res.Settings); !bytes.Equal(after, changed) {
		t.Fatal("doctor edited settings")
	}
}
