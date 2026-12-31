package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const nowhere = "http://127.0.0.1:1"

func TestTheSignInKeyIsNotHandedToAnyProgramThatSatelleStarts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	private := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	stand, err := filepath.Abs("testdata/bin")
	w.must(err)
	bin := filepath.Join(w.stage, "bin")
	path := stand + ":" + os.Getenv("PATH")
	for _, name := range []string{"claude", "grok", "git", "ps"} {
		w.script(filepath.Join(bin, name), `env > "$STAGE/`+name+`.$$.part"
mv "$STAGE/`+name+`.$$.part" "$STAGE/`+name+`.$$.env"
PATH="${PATH%%`+bin+`:*}`+path+`"
exec `+name+` "$@"`)
	}
	w.script(w.path("scripts/vet"), `env > "$STAGE/script.$$.part"
mv "$STAGE/script.$$.part" "$STAGE/script.$$.env"`)
	w.commit(w.factory, "Look at the environment")
	w.env = append(w.env, "PATH="+bin+":"+path, "SATELLE_AGENT_SIGNIN_KEY="+private)
	w.ok("apply")
	id := w.story("Look", "make parts/x 1 | 1")
	w.serve()
	w.until("a script and an agent have run", func() bool {
		scripts, _ := filepath.Glob(filepath.Join(w.stage, "script.*.env"))
		agents, _ := filepath.Glob(filepath.Join(w.stage, "claude.*.env"))
		return len(scripts) != 0 && len(agents) != 0
	})
	w.stop()
	w.refused("127.0.0.1:1", "login", nowhere, "--key")
	w.refused("127.0.0.1:1", "login", nowhere, "--key-from", `env > "$STAGE/from.1.env"; echo '`+private+`'`)
	for _, name := range []string{"claude", "git", "ps", "script", "from"} {
		files, _ := filepath.Glob(filepath.Join(w.stage, name+".*.env"))
		if len(files) == 0 {
			t.Errorf("AC2: %s was not started for %s", name, id)
		}
		for _, file := range files {
			data, err := os.ReadFile(file)
			w.must(err)
			if text := string(data); !strings.Contains(text, "STAGE=") || strings.Contains(text, "SATELLE_AGENT_SIGNIN_KEY") || strings.Contains(text, private) {
				t.Errorf("AC2: the environment of %s holds the key, or nothing", filepath.Base(file))
			}
		}
	}
}

func TestAKeyThatIsMissingOrWrongIsRefusedAndNotRepeated(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refused("set SATELLE_AGENT_SIGNIN_KEY, or name with --key-from", "login", nowhere, "--key")
	w.refused("--key-from failed: exit status 3: the store is shut", "login", nowhere, "--key-from", "echo the store is shut >&2; exit 3")
	w.refused("satelle COMMAND", "login", nowhere, "--key-from")
	w.refused("satelle COMMAND", "login", nowhere, "--key", "--device")
	for name, args := range map[string][]string{
		"the variable":         {"login", nowhere, "--key"},
		"a command":            {"login", nowhere, "--key", "--key-from", "echo not-a-private-key"},
		"a command that fails": {"login", nowhere, "--key-from", "echo not-a-private-key | tee /dev/stderr; exit 1"},
	} {
		w.env = append(w.env, "SATELLE_AGENT_SIGNIN_KEY=not-a-private-key")
		out, err := w.run(args...)
		if err == nil || strings.Contains(strings.ReplaceAll(out, "--key", ""), "not-a-private-key") {
			t.Errorf("AC2: a wrong key of %s: %v\n%s", name, err, out)
		}
	}
	w.env = append(w.env, "SATELLE_SESSION=s")
	for _, act := range [][]string{{"login", nowhere, "--key"}, {"key", "new", "x", "--to", "cat"}, {"key", "ls"}, {"key", "revoke", "x"}} {
		w.refused("is refused: this is an agent's session", act...)
	}
}

func TestKeyNewRefusesWithoutACommandForThePrivateHalfOrTheFactoryOfAKeyForWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, c := range []struct {
		want string
		args []string
	}{
		{"name with --to the command", []string{"new", "ci"}},
		{"satelle COMMAND", []string{"new", "ci", "--to"}},
		{"satelle COMMAND", []string{"new", "--to", "cat"}},
		{"satelle COMMAND", nil},
		{"satelle COMMAND", []string{"nothing"}},
		{"run satelle login URL", []string{"new", "ci", "--to", "cat"}},
		{"name with --factory the factory that a key for work only is for", []string{"new", "ci", "--to", "cat", "--work"}},
		{"run satelle login URL", []string{"new", "ci", "--to", "cat", "--work", "--factory", "trial"}},
	} {
		w.refused(c.want, append([]string{"key"}, c.args...)...)
	}
}
