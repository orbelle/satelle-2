package factory_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

const claudeFile = ".claude/settings.json"

type permitting struct {
	t    *testing.T
	home string
}

func newPermitting(t *testing.T) permitting {
	home := hosttest.AtHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	return permitting{t, home}
}

func (p permitting) shown(root string, asked map[string]string) *factory.Automode {
	p.t.Helper()
	m, err := factory.AutomodeOf("claude", root, asked)
	hosttest.Must(p.t, err)
	return m
}

func (p permitting) install(root string, asked map[string]string) {
	p.t.Helper()
	_, err := p.shown(root, asked).Install()
	hosttest.Must(p.t, err)
}

func (p permitting) allows(want ...string) {
	p.t.Helper()
	list, err := factory.ClaudeAllows([]byte(hosttest.Read(p.t, p.home, claudeFile)))
	hosttest.Must(p.t, err)
	if !slices.Equal(list, want) {
		p.t.Fatalf("the list is %q, not %q", list, want)
	}
}

func (p permitting) settings(allow ...string) {
	p.t.Helper()
	list, err := json.Marshal(allow)
	hosttest.Must(p.t, err)
	hosttest.Write(p.t, filepath.Join(p.home, claudeFile), `{"autoMode":{"allow":`+string(list)+`}}`)
}

func (p permitting) files() string {
	p.t.Helper()
	files, err := filepath.Glob(filepath.Join(p.home, claudeFile+"*"))
	hosttest.Must(p.t, err)
	record, _ := os.ReadFile(filepath.Join(p.home, "config/satelle/automode/claude.json"))
	return strings.Join(files, "\n") + "\n" + string(record)
}

func TestOnlyTheEntriesOfThisFactoryChangeInAutoMode(t *testing.T) {
	p := newPermitting(t)
	hosttest.Write(t, filepath.Join(p.home, claudeFile), `{"count":12345678901234567890,"note":"<a> & b","permissions":{"deny":["Read(secret)"]},
"autoMode":{"environment":["the office"],"soft_deny":["$defaults","no pushing"],"hard_deny":["no deleting"],"allow":["mine","$defaults","shared"]}}`)
	p.install("/a", map[string]string{"one": "a one", "two": "a two", "same": "shared"})
	p.install("/b", map[string]string{"one": "b one", "two": "a two"})
	p.allows("mine", "$defaults", "shared", "a one", "a two", "b one")

	p.install("/a", map[string]string{"one": "a new one"})
	p.allows("mine", "$defaults", "shared", "a new one", "b one")
	var kept struct {
		Count       json.Number
		Note        string
		Permissions struct{ Deny []string }
		AutoMode    struct {
			Environment []string
			Soft        []string `json:"soft_deny"`
			Hard        []string `json:"hard_deny"`
		}
	}
	hosttest.Must(t, json.Unmarshal([]byte(hosttest.Read(t, p.home, claudeFile)), &kept))
	if kept.Count != "12345678901234567890" || kept.Note != "<a> & b" || !slices.Equal(kept.Permissions.Deny, []string{"Read(secret)"}) ||
		!slices.Equal(kept.AutoMode.Environment, []string{"the office"}) || !slices.Equal(kept.AutoMode.Soft, []string{"$defaults", "no pushing"}) ||
		!slices.Equal(kept.AutoMode.Hard, []string{"no deleting"}) {
		t.Errorf("something else changed: %+v", kept)
	}

	p.settings("mine", "b one")
	p.install("/b", map[string]string{"one": "b one", "two": "a new one"})
	p.allows("mine", "b one", "a new one")
	if m := p.shown("/a", nil); len(m.Changes) != 0 {
		t.Errorf("a factory takes away what another one wrote: %+v", m.Changes)
	}
	p.install("/b", nil)
	p.allows("mine")

	p.settings()
	p.install("/a", map[string]string{"one": "a one"})
	p.allows("$defaults", "a one")
	p.install("/a", nil)
	p.allows("$defaults")
}

func TestAnInstallThatDidNotFinishClaimsNothingItDidNotWrite(t *testing.T) {
	p := newPermitting(t)
	p.settings("mine")
	p.install("/a", map[string]string{"one": "first"})
	asked := map[string]string{"one": "first", "two": "second"}

	before := p.files()
	m := p.shown("/a", asked)
	p.settings("mine", "first", "second")
	_, err := m.Install()
	hosttest.Holds(t, err, "has changed since it was shown")
	if after := p.files(); after != before {
		t.Errorf("a refused install left\n%s\nand not\n%s", after, before)
	}
	if m := p.shown("/a", map[string]string{"one": "first"}); len(m.Changes) != 0 {
		t.Errorf("the entry of the person is taken away: %+v", m.Changes)
	}

	p.settings("mine", "first")
	m = p.shown("/a", asked)
	part := filepath.Join(p.home, claudeFile+".part")
	hosttest.Must(t, os.Mkdir(part, 0o700))
	if _, err := m.Install(); err == nil {
		t.Fatal("an install that could not write says nothing")
	}
	hosttest.Must(t, os.Remove(part))
	p.settings("mine", "first", "second")
	if m := p.shown("/a", nil); !slices.Equal(m.Changes, []factory.Permitted{{Old: "first"}}) {
		t.Errorf("after a write that failed it would change %+v", m.Changes)
	}

	p.settings("mine", "first")
	m = p.shown("/a", asked)
	hosttest.Must(t, m.Keep(factory.Permits{Entries: m.Before, Next: &factory.Unfinished{Entries: m.After, Settings: factory.Sum(m.Made)}}))
	if m := p.shown("/a", nil); !slices.Equal(m.Changes, []factory.Permitted{{Old: "first"}}) {
		t.Errorf("before the settings were written it would change %+v", m.Changes)
	}
	hosttest.Write(t, filepath.Join(p.home, claudeFile), string(m.Made))
	if m := p.shown("/a", nil); !slices.Equal(m.Changes, []factory.Permitted{{Old: "first"}, {Old: "second"}}) {
		t.Errorf("after the settings were written it would change %+v", m.Changes)
	}
}

func TestSettingsThatCannotBeReadAreLeft(t *testing.T) {
	p := newPermitting(t)
	path := filepath.Join(p.home, claudeFile)
	asked := map[string]string{"one": "a one"}
	for _, text := range []string{`{"autoMode":`, `[]`, `null`, `{} more`, `{"autoMode":[]}`, `{"autoMode":{"allow":"all"}}`, `{"autoMode":{"allow":["mine",1]}}`} {
		hosttest.Write(t, path, text)
		_, err := factory.AutomodeOf("claude", "/a", asked)
		hosttest.Holds(t, err, path)
		if now := hosttest.Read(t, p.home, claudeFile); now != text {
			t.Errorf("%s became %s", text, now)
		}
	}

	target := filepath.Join(p.home, "dotfiles", "settings.json")
	hosttest.Must(t, os.Remove(path))
	hosttest.Must(t, os.Symlink(target, path))
	_, err := factory.AutomodeOf("claude", "/a", asked)
	hosttest.Holds(t, err, "is a link to nothing")
	hosttest.Write(t, target, "{}")
	p.install("/a", asked)
	p.allows("$defaults", "a one")
	if to, err := os.Readlink(path); err != nil || to != target {
		t.Errorf("the settings are no longer a link: %s %v", to, err)
	}
}
