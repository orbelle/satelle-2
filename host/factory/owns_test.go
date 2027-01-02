package factory_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	stopHook = `{"type":"command","command":"satelle may-stop || exit 1","timeout":30}`
	ownsHook = `{"type":"command","command":"satelle may-change || exit 1","timeout":30}`
)

func TestCheckAndApplyRefuseAnOwnsFileThatIsWrong(t *testing.T) {
	w := hosttest.NewSmall(t)
	w.Put(nil)
	applied, err := w.Source()
	hosttest.Must(t, err)
	entry := func(repositories, rest string) string {
		return "[[owns]]\nrepositories = [" + repositories + "]\n" + rest + "\n"
	}
	const press = `commands = ["press"]`
	for _, c := range []struct{ name, text, want string }{
		{"an unknown key", entry(`"child"`, press+"\ncolour = 1"), "owns.toml: unknown key owns.colour"},
		{"no time for an exception", "longest_exception = \"0s\"\n" + entry(`"child"`, press), "owns.toml: longest_exception is 0s"},
		{"a time that is none", "longest_exception = \"-1h\"\n" + entry(`"child"`, press), `"-1h" is not a length of time`},
		{"an unknown repository", entry(`"moon"`, press), `owns.toml: entry 1 names repository "moon", and satelle.toml does not hold it`},
		{"an unknown workflow", entry(`"child"`, press+"\nsteps = { gone = [\"first\"] }"), `owns.toml: entry 1 names workflow "gone", and workflows/ does not hold it`},
		{"an unknown step", entry(`"child"`, press+"\nsteps = { small = [\"first\", \"gone\"] }"), `owns.toml: entry 1 names step "gone", and workflow small does not hold it`},
		{"no repository", "[[owns]]\n" + press + "\n", "owns.toml: entry 1 names no repository"},
		{"a blank repository", entry(`""`, press), "owns.toml: entry 1 has an empty name in repositories"},
		{"no command", entry(`"child"`, `reads = ["press show"]`), "owns.toml: entry 1 names no command"},
		{"a blank command", entry(`"child"`, `commands = [" "]`), "owns.toml: entry 1 has an empty text in commands"},
		{"a blank read", entry(`"child"`, press+"\nreads = [\"\"]"), "owns.toml: entry 1 has an empty text in reads"},
		{"empty steps", entry(`"child"`, press+"\nsteps = {}"), "owns.toml: entry 1 has steps without a workflow"},
		{"a workflow without steps", entry(`"child"`, press+"\nsteps = { small = [] }"), `owns.toml: entry 1 names workflow "small" without a step`},
		{"a command in two entries", entry(`"child"`, `commands = ["press print"]`) + entry(`"factory"`, `commands = ["bin/press  print"]`), `owns.toml: entry 2 lists "press print", which entry 1 lists already`},
		{"a command that is owned and reads", entry(`"child"`, press+"\nreads = [\"press\"]"), `owns.toml: entry 1 lists "press", which entry 1 lists already`},
	} {
		t.Run(c.name, func(t *testing.T) {
			hosttest.Write(t, filepath.Join(w.Root, factory.Folder, factory.OwnsFile), c.text)
			_, err := factory.Check(w.Root)
			hosttest.Holds(t, err, c.want)
			hosttest.Git(t, w.Root, "add", "--all")
			hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Break it")
			_, err = w.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{})
			hosttest.Holds(t, err, c.want)
			if now, err := w.Source(); err != nil || now != applied {
				t.Errorf("it was applied all the same: %s, %v", now, err)
			}
		})
	}
	w.Put(map[string]string{factory.OwnsFile: "longest_exception = \"4h\"\n" + hosttest.PressOwns + "steps = { small = [\"first\"] }\n" + entry(`"factory", "child"`, `commands = ["ink"]`)})
	if _, err := factory.Check(w.Root); err != nil {
		t.Errorf("a sound file is refused: %v", err)
	}
}

func TestAnAgentRunsAnOwnedCommandOnlyForItsRepositoryAndAtItsStep(t *testing.T) {
	const twice = "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\ncommands = [\"small\"]\npass = \"second\"\n" +
		"[steps.second]\nagent = \"coder\"\nskill = \"do\"\npass = \"last\"\n[steps.last]\nend = true\n"
	for _, c := range []struct {
		name, repository, owns string
		asked, refused         bool
	}{
		{"its repository and its step", "child", hosttest.PressOwns + "steps = { small = [\"first\"] }\n", true, false},
		{"its repository at another step", "child", hosttest.PressOwns + "steps = { small = [\"second\"] }\n", true, true},
		{"its repository in an entry without steps", "child", hosttest.PressOwns, true, false},
		{"another repository", "factory", hosttest.PressOwns, true, true},
		{"another repository at the step", "factory", hosttest.PressOwns + "steps = { small = [\"first\"] }\n", true, true},
		{"nothing says who owns what", "factory", "", false, false},
	} {
		for program, asks := range map[string]string{
			"claude": "line=$(sed -n 's/^{\"hooks\".*\"command\":\"\\([^\"]* may-change [^\"]*\\)\".*/\\1/p' \"$0.told\")\n" +
				"[ -z \"$line\" ] || echo '{\"tool_input\":{\"command\":\"cd x && press print\"}}' | CLAUDE_PROJECT_DIR=$PWD sh -c \"$line\"",
			"grok": "echo '{\"tool_input\":{\"command\":\"cd x && press print\"}}' | \"$SATELLE\" may-change",
			"agy":  "echo '{\"toolCall\":{\"args\":{\"CommandLine\":\"cd x && press print\"}}}' | \"$SATELLE\" may-change",
		} {
			t.Run(program+", "+c.name, func(t *testing.T) {
				w, out := hosttest.NewSmall(t), t.TempDir()
				files := hosttest.AgentWork("workflows/small.toml", twice, factory.AgentsFile, strings.Replace(hosttest.Coder, `"claude"`, `"`+program+`"`, 1))
				if c.owns != "" {
					files[factory.OwnsFile] = c.owns
				}
				w.Put(files)
				p := w.Story("sto_1", c.repository)
				if factory.Exists(filepath.Join(p.Dir, factory.Hooked[program].File)) {
					t.Fatal("the checkout has settings of its own")
				}
				w.Recorded("sto_1")
				begun := w.Begin("sto_1", w.Me())
				begun.Family = "one"
				started := hosttest.StandIns(t, map[string]string{program: "{\n" + asks + "\n} > '" + out + "/said' 2>&1\necho $? > '" + out + "/code'\n" + hosttest.SaysPassed[program]})
				if r := w.Runner(w.Perform).Run(t.Context(), begun); r.Verdict != engine.Passed {
					t.Fatalf("%+v", r)
				}
				if given := strings.Contains(strings.Join(started(program), "\n"), " may-change "); given != (c.asked && program == "claude") {
					t.Fatalf("that the agent was given the hook is %v", given)
				}
				if code := hosttest.Read(t, out, "code"); code != "0\n" {
					t.Fatalf("the hook ended with %s: %s", code, hosttest.Read(t, out, "said"))
				}
				refusal := hosttest.RefusalIn(t, hosttest.Read(t, out, "said"))
				if (refusal != "") != c.refused {
					t.Errorf("the agent reads %q", refusal)
				}
				if c.refused && !strings.Contains(refusal, "writes the change into the reason of its verdict") {
					t.Errorf("the refusal does not say what an agent of a step does: %s", refusal)
				}
			})
		}
	}
}

func TestAnOwnedCommandIsFoundWhereverItRunsAndNotWhereItIsOnlyNamed(t *testing.T) {
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{factory.OwnsFile: hosttest.PressOwns})
	t.Setenv("CLAUDE_PROJECT_DIR", w.Root)
	for refused, commands := range map[bool][]string{
		true: {
			"press print", "press", "cd x && press print", "A=b press print", "A=b; press print", "export A=b && press print", "ls; press print", "ls | press print",
			"ls || press print", "ls\npress print", "(press print)", "if true; then press print; fi", "./bin/press print", `"$HOME/bin/press" print`, "~/bin/press print", `pr\ess print`, `'press' "print"`,
			"plates.sh go now", "sh ./plates.sh go", "/bin/bash -x tools/plates.sh go", "bash -c 'cd x && press print'", `sh -c "cd $DIR && press print"`,
			"bash -euo pipefail -c 'press print'", "bash -ceuo pipefail 'press print'", "bash -- plates.sh go", `bash -c "bash -c 'press print'"`,
			"echo $(press print)", "cat <(press print)", "press show && press print", "press print; bash -c 'if'",
		},
		false: {
			"press show", "press show all", "cd x && press show", "bash -c 'press show'", "ls", "", "presses print", "plates.sh", "sh ./plates.sh stop", "bash", "bash -c ls",
			"echo press print", "grep 'x; press print' .", "echo 'press print' | cat", `printf '%s\n' "a && press print"`,
			"cat <<'EOF'\npress print\n$(press print)\nEOF", "git commit -m \"$(cat <<'EOF'\nTell it's (how\npress print\nruns\nEOF\n)\"",
		},
	} {
		for _, command := range commands {
			call, err := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": command}})
			hosttest.Must(t, err)
			var out bytes.Buffer
			if err := factory.MayChange(t.Context(), bytes.NewReader(call), &out, nil); err != nil {
				t.Errorf("%q: %v", command, err)
				continue
			}
			if refusal := hosttest.RefusalIn(t, out.String()); (refusal != "") != refused {
				t.Errorf("%q is answered with %q", command, refusal)
			}
		}
	}
}

func TestInstallingTheOwnsHookKeepsEveryOtherHookAndSetting(t *testing.T) {
	testutil.Beside(t)
	const others = `"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./lint.sh","timeout":7.50},{"type":"command","command":"satelle"}]}`
	const earlier = `,{"hooks":[` + ownsHook + `]}`
	const rest = `"Stop":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}],"SessionStart":[{"hooks":[` + factory.BriefHook + `]}]`
	installed := func(b factory.Briefing, err error) factory.Briefing {
		t.Helper()
		hosttest.Must(t, err)
		return b
	}
	for _, c := range []struct{ program, file, key, matcher string }{
		{"claude", claudeFile, "hooks", "Bash|Monitor"},
		{"grok", ".grok/hooks/satelle.json", "hooks", "Bash|Monitor"},
		{"agy", ".agents/hooks.json", "satelle-owns", "run_command"},
	} {
		opening := strings.Replace(opening, `"hooks"`, `"lint":{"Stop":[{"command":"./lint.sh"}]},"`+c.key+`"`, 1)
		added := `,{"matcher":"` + c.matcher + `","hooks":[` + ownsHook + `]}`
		dir, _ := checkout(t, `{}`)
		file := filepath.Join(dir, c.file)
		hosttest.Write(t, file, opening+`{`+others+earlier+`],`+rest+`}`+closing)
		if b := installed(factory.InstallOwns(dir, c.program)); !b.Changed || !slices.Equal(b.Taken, []factory.Hook{{Event: "PreToolUse", Calls: "satelle may-change"}}) {
			t.Errorf("%s: it did %+v", c.program, b)
		}
		made := hosttest.Read(t, dir, c.file)
		inside, starts := strings.CutPrefix(made, opening)
		inside, ends := strings.CutSuffix(inside, closing)
		if !starts || !ends || !factory.SameJSON([]byte(inside), []byte(`{`+others+added+`],`+rest+`}`)) || !strings.Contains(inside, "7.50") {
			t.Fatalf("%s: the settings are now\n%s", c.program, made)
		}
		before, err := os.Stat(file)
		hosttest.Must(t, err)
		b := installed(factory.InstallOwns(dir, c.program))
		after, err := os.Stat(file)
		hosttest.Must(t, err)
		if b.Changed || !os.SameFile(before, after) || hosttest.Read(t, dir, c.file) != made {
			t.Errorf("%s: run again it changes the file:\n%s", c.program, hosttest.Read(t, dir, c.file))
		}
		if c.program == "claude" {
			if b := installed(factory.InstallBrief(dir, "claude", hasStatus)); len(b.Taken) != 1 || b.Taken[0].Event != "Stop" {
				t.Errorf("install brief took away %+v", b.Taken)
			}
			if now := hosttest.Read(t, dir, claudeFile); strings.Count(now, "may-change") != 1 {
				t.Errorf("after install brief the settings are\n%s", now)
			}
		}
		bare, _ := checkout(t, `{}`)
		installed(factory.InstallOwns(bare, c.program))
		if now := hosttest.Read(t, bare, c.file); !factory.SameJSON([]byte(now), []byte(`{"`+c.key+`":{"PreToolUse":[`+added[1:]+`]}}`)) {
			t.Errorf("%s: without hooks the file became\n%s", c.program, now)
		}
	}
}

func TestTheOwnsExtensionOfPiIsWrittenOnceAndAnotherTextIsLeft(t *testing.T) {
	testutil.Beside(t)
	dir, _ := checkout(t, `{}`)
	const file = ".pi/extensions/satelle-owns.ts"
	b, err := factory.InstallOwns(dir, "pi")
	hosttest.Must(t, err)
	made := hosttest.Read(t, dir, file)
	if !b.Changed || made == "" {
		t.Errorf("it did %+v and wrote %q", b, made)
	}
	if b, err := factory.InstallOwns(dir, "pi"); err != nil || b.Changed || hosttest.Read(t, dir, file) != made {
		t.Errorf("run again it did %+v: %v", b, err)
	}
	for _, text := range []string{"export default () => {};\n", "{}\n", ""} {
		hosttest.Write(t, filepath.Join(dir, file), text)
		_, err := factory.InstallOwns(dir, "pi")
		hosttest.Holds(t, err, filepath.Join(dir, file))
		hosttest.Holds(t, err, "left as it is")
		if now := hosttest.Read(t, dir, file); now != text {
			t.Errorf("%q became %q", text, now)
		}
	}
}
