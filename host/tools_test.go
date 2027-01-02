package host

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func shelfOfTools(t *testing.T, files map[string]string) (address string) {
	t.Helper()
	return shelfThat(t, func(w http.ResponseWriter, r *http.Request) {
		text, found := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(text))
	})
}

func shelfThat(t *testing.T, answers http.HandlerFunc) (address string) {
	t.Helper()
	before := http.DefaultClient.Transport
	http.DefaultClient.Transport = servesInMemory(t, answers)
	t.Cleanup(func() { http.DefaultClient.Transport = before })
	return "https://shelf.example/"
}

func summed(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

func packedTool(t *testing.T, files map[string]string) string {
	t.Helper()
	var packed bytes.Buffer
	tarred := tar.NewWriter(&packed)
	for name, text := range files {
		mode := int64(0o755)
		if strings.HasSuffix(name, "README") {
			mode = 0o644
		}
		must(t, tarred.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(text))}))
		_, err := tarred.Write([]byte(text))
		must(t, err)
	}
	must(t, tarred.Close())
	return packed.String()
}

func listOf(name, version string) string {
	return listAt(name, version, "https://tools.example/"+name, summed(name))
}

func listAt(name, version, url, sum string) string {
	return fmt.Sprintf("[tools.%s]\nversion = %q\nurl = %q\nsha256 = %q\n", name, version, url, sum)
}

func (w *trial) gets(name, version string) {
	w.t.Helper()
	at := filepath.Join(w.toolsDir(), "bin", name)
	write(w.t, at+".part", "#!/bin/sh\necho "+name+" "+version+"\n")
	must(w.t, os.Chmod(at+".part", 0o755))
	must(w.t, os.Rename(at+".part", at))
}

func TestAFileWithAnotherSumIsRefusedAndNeverRun(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	program := "#!/bin/sh\ntouch " + ran + "\necho quill 1.2\n"
	from := shelfOfTools(t, map[string]string{"quill": program})
	tool := Tool{Version: "1.2", URL: from + "quill", SHA256: summed("another")}
	at := filepath.Join(dir, "tools")
	err := tool.install(t.Context(), "quill", at)
	holds(t, err, "the sha256 of "+from+"quill is "+summed(program)+", and tools.toml says "+summed("another"))
	if exists(ran) || exists(filepath.Join(at, "bin", "quill")) {
		t.Error("AC3: a file with another sum was run or linked")
	}
	if left, err := os.ReadDir(filepath.Join(at, "quill")); err != nil || len(left) != 0 {
		t.Errorf("of the refused file this was kept: %v, %v", left, err)
	}
	tool.SHA256 = summed(program)
	must(t, tool.install(t.Context(), "quill", at))
	if !exists(ran) {
		t.Error("AC3: the right file was not checked")
	}
	tool.Version = "1.3"
	holds(t, tool.install(t.Context(), "quill", filepath.Join(dir, "newer")), "quill --version does not say 1.3: quill 1.2")
}

func TestAToolNeedsAVersionAnHttpsAddressAndASum(t *testing.T) {
	t.Parallel()
	const nobodyHolds = `tools.toml: tools.quill.secrets names secret "NOBODY", and satelle.toml does not hold it`
	const noRepository = `tools.toml: tools.quill.repositories names repository "nowhere", and satelle.toml does not hold it`
	const noWorkflow = `tools.toml: tools.quill.workflows names workflow "nothing", and workflows/ does not hold it`
	const both = "secrets = [\"BUILDER\"]\n"
	w := newTrial(t)
	w.vault("echo x")
	sum := summed("x")
	file := func(version, url, sum, more string) string {
		return fmt.Sprintf("[tools.quill]\nversion = %q\nurl = %q\nsha256 = %q\n%s", version, url, sum, more)
	}
	for text, want := range map[string]string{
		file("", "https://x.example/q", sum, ""):                                          "tools.quill.version is missing",
		file("1", "http://x.example/q", sum, ""):                                          "tools.quill.url is not an https address",
		file("1", "https://ann:word@x.example/q", sum, ""):                                "tools.quill.url: ",
		file("1", "https://x.example/q", sum[1:], ""):                                     "tools.quill.sha256 is not the 64 hex digits of a sha256",
		file("1", "https://x.example/q", sum, "bin = [\"../q\"]\n"):                       "tools.quill.bin names a program outside its archive",
		file("1", "https://x.example/q", sum, "colour = \"blue\"\n"):                      "colour",
		strings.Replace(file("1", "https://x.example/q", sum, ""), "quill", "\"a/b\"", 1): "is no name of a file",
		file("1", "https://x.example/q", sum, "secrets = []\n"):                           "tools.quill.secrets is empty",
		file("1", "https://x.example/q", sum, "secrets = [\"NOBODY\"]\n"):                 nobodyHolds,
		file("1", "https://x.example/q", sum, "repositories = []\n"):                      "tools.quill.repositories is empty",
		file("1", "https://x.example/q", sum, "workflows = []\n"):                         "tools.quill.workflows is empty",
		file("1", "https://x.example/q", sum, "repositories = [\"\"]\n"):                  "tools.quill.repositories holds an empty name",
		file("1", "https://x.example/q", sum, "workflows = [\"\"]\n"):                     "tools.quill.workflows holds an empty name",
		file("1", "https://x.example/q", sum, both+"repositories = [\"child\"]\n"):        "tools.quill has secrets beside repositories or workflows",
		file("1", "https://x.example/q", sum, both+"workflows = [\"delivery\"]\n"):        "tools.quill has secrets beside repositories or workflows",
		file("1", "https://x.example/q", sum, "repositories = [\"nowhere\"]\n"):           noRepository,
		file("1", "https://x.example/q", sum, "workflows = [\"nothing\"]\n"):              noWorkflow,
	} {
		write(t, filepath.Join(w.Root, folder, toolsFile), text)
		_, err := Check(w.Root)
		holds(t, err, want)
		if strings.Contains(err.Error(), "word") {
			t.Errorf("AC5: a sign-in is said: %v", err)
		}
	}
	write(t, filepath.Join(w.Root, folder, toolsFile), file("1", "https://x.example/q", sum, "bin = [\"q/bin/quill\"]\ncheck = [\"version\"]\nsecrets = [\"BUILDER\"]\n"))
	if _, err := Check(w.Root); err != nil {
		t.Errorf("AC3: %v", err)
	}
	write(t, filepath.Join(w.Root, folder, toolsFile), file("1", "https://x.example/q", sum, "repositories = [\"child\"]\nworkflows = [\"delivery\"]\n"))
	if _, err := Check(w.Root); err != nil {
		t.Errorf("a tool of a repository and a workflow that are there is refused: %v", err)
	}
	w.apply()
	for more, want := range map[string]string{"secrets = [\"NOBODY\"]\n": nobodyHolds, "repositories = [\"nowhere\"]\n": noRepository, "workflows = [\"nothing\"]\n": noWorkflow} {
		write(t, filepath.Join(w.Root, folder, toolsFile), file("1", "https://x.example/q", sum, more))
		git(t, w.Root, "add", "--all")
		git(t, w.Root, "commit", "--quiet", "-m", "Name what is not there")
		_, err := w.Apply(t.Context(), Caller{Actor: ann}, Exception{})
		holds(t, err, want)
	}
}

func TestAToolIsTheFileItselfOrProgramsOfAnArchive(t *testing.T) {
	t.Setenv("TRIAL_TOKEN", "a-value-of-the-start")
	packed := packedTool(t, map[string]string{
		"pen-2/bin/pen": "#!/bin/sh\ntest \"$1\" = version && echo \"pen 2.0 ${TRIAL_TOKEN-}\"\n", "pen-2/bin/nib": "#!/bin/sh\necho nib\n", "pen-2/README": "read me\n",
	})
	quill := "#!/bin/sh\necho quill 1.2\n"
	from := shelfOfTools(t, map[string]string{"pen.tar": packed, "quill-linux": quill})
	at := t.TempDir()
	pen := Tool{Version: "2.0", URL: from + "pen.tar", SHA256: summed(packed), Bin: []string{"pen-2/bin/pen", "pen-2/bin/nib"}, Check: []string{"version"}}
	must(t, pen.install(t.Context(), "pen", at))
	must(t, Tool{Version: "1.2", URL: from + "quill-linux", SHA256: summed(quill)}.install(t.Context(), "quill", at))
	for name, want := range map[string]string{"quill": "quill 1.2\n", "nib": "nib\n"} {
		if out, err := exec.Command(filepath.Join(at, "bin", name)).CombinedOutput(); err != nil || string(out) != want {
			t.Errorf("AC3: %s says %q, %v", name, out, err)
		}
	}
	pen.Version = "a-value-of-the-start"
	if err := pen.install(t.Context(), "pen", t.TempDir()); err == nil {
		t.Error("AC5: the check of a tool is given a secret of the start")
	}
	pen.Version, pen.Bin = "2.0", []string{"pen-2/README"}
	holds(t, pen.install(t.Context(), "pen", t.TempDir()), "holds no program pen-2/README")
	if entries, err := os.ReadDir(filepath.Join(at, "bin")); err != nil || len(entries) != 3 {
		t.Errorf("AC3: the PATH has %v, %v", entries, err)
	}
}

func TestANewerVersionLeavesTheOneThatRunsInItsPlace(t *testing.T) {
	const program = "#!/bin/sh\ntest \"$1\" != --version || { echo quill VERSION; exit; }\nat=$(dirname \"$(readlink -f \"$0\")\")\necho begun\nread go\ncat \"$at/README\"\n"
	tool := func(version string) (Tool, string) {
		packed := packedTool(t, map[string]string{"quill": strings.Replace(program, "VERSION", version, 1), "README": "the words of " + version + "\n"})
		return Tool{Version: version, SHA256: summed(packed), Bin: []string{"quill"}}, packed
	}
	older, first := tool("1.2")
	newer, second := tool("1.3")
	from, at := shelfOfTools(t, map[string]string{"older": first, "newer": second}), t.TempDir()
	older.URL, newer.URL = from+"older", from+"newer"
	link := filepath.Join(at, "bin", "quill")
	must(t, older.install(t.Context(), "quill", at))
	runs := exec.CommandContext(t.Context(), link)
	in, err := runs.StdinPipe()
	must(t, err)
	out, err := runs.StdoutPipe()
	must(t, err)
	must(t, runs.Start())
	said := bufio.NewReader(out)
	if line, err := said.ReadString('\n'); line != "begun\n" {
		t.Fatalf("the older one says %q, %v", line, err)
	}
	must(t, newer.install(t.Context(), "quill", at))
	if got, err := exec.Command(link, "--version").Output(); err != nil || string(got) != "quill 1.3\n" {
		t.Errorf("what starts now says %q, %v", got, err)
	}
	must(t, older.install(t.Context(), "quill", at))
	must(t, in.Close())
	if line, err := said.ReadString('\n'); line != "the words of 1.2\n" {
		t.Errorf("the one that ran says %q, %v", line, err)
	}
	runs.Wait()
}

func TestThePauseBetweenInstallsGrowsToALimitAndANewVersionDoesNotWait(t *testing.T) {
	t.Parallel()
	var s fits
	now := time.Now()
	older, newer := Tool{Version: "1.2", Bin: []string{"quill"}}, Tool{Version: "1.3", Bin: []string{"quill"}}
	fails := func(tool Tool, seconds ...time.Duration) {
		t.Helper()
		for i, pause := range seconds {
			if !s.due("quill", tool, true, now) {
				t.Fatalf("attempt %d of %s does not begin after its pause", i+1, tool.Version)
			}
			s.tried("quill", tool, errors.New("gone"), now)
			now = now.Add(pause * time.Second)
			if s.due("quill", tool, true, now.Add(-time.Millisecond)) {
				t.Errorf("after attempt %d of %s the pause is shorter than %d seconds", i+1, tool.Version, pause)
			}
		}
	}
	fails(older, 5, 10, 20, 40, 80, 160, 300, 300)
	s.tried("quill", older, errors.New("gone"), now)
	fails(newer, 5, 10)
	s.tried("quill", newer, nil, now)
	now = now.Add(time.Hour)
	if s.due("quill", newer, false, now) {
		t.Error("a tool that is there is installed again")
	}
	fails(newer, 5)
}

func TestAnInstalledToolIsUsedByWhatItsFactoryStartsAndByNoOther(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		const tells = "command -v quill > \"$at/told-WHO\" || echo nothing > \"$at/told-WHO\"\n"
		tell := func(at, who string) string { return "at=" + at + "\n" + strings.ReplaceAll(tells, "WHO", who) }
		runsAs(t, "tells-its-quill", "cat > /dev/null\n"+tell("$SATELLE_FACTORY/..", "agent")+`echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"told"}}'`+"\n")
		files := agentWork(agentsFile, strings.Replace(coder, "model = \"coder\"", "model = \"tells-its-quill\"", 1),
			configFile, "name = \"trial\"\n[machine]\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nsecrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n",
			"workflows/small.toml", strings.Replace(works, "pass = \"last\"", "pass = \"second\"\n[steps.second]\ncommand = \"small\"\nsecrets = [\"ONE\"]\npass = \"last\"", 1),
			"scripts/small", "#!/bin/sh\n"+tell("$SATELLE_FACTORY/..", "script"), "scripts/one", "#!/bin/sh\n"+tell("..", "secret")+"echo a-value-of-one-4713\n")
		has, other := alone(t, files), alone(t, files)
		has.gets("quill", "1.2")
		for m, want := range map[*member]string{has: filepath.Join(has.toolsDir(), "bin", "quill"), other: "nothing"} {
			m.serve()
			m.raise("sto_1")
			m.until("the story ends", func() bool { return m.ended("sto_1") })
			for _, who := range []string{"agent", "script", "secret"} {
				if got := strings.TrimSpace(read(t, filepath.Dir(m.Root), "told-"+who)); got != want {
					t.Errorf("the %s finds %s, and not %s", who, got, want)
				}
			}
		}
	})
}

func TestAMachineThatIsAloneRunsNoScriptWithoutItsTool(t *testing.T) {
	virtually(t, func(t *testing.T) {
		const right = "#!/bin/sh\necho quill 1.2\n"
		var asked atomic.Int32
		from := shelfThat(t, func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			w.Write([]byte(right))
		})
		m := alone(t, map[string]string{toolsFile: listAt("quill", "1.2", from+"quill", summed(right))})
		m.serve()
		m.raise("sto_1")
		lack := "tool quill 1.2: quill is not on the PATH; install quill 1.2 from " + from + "quill on the PATH of its login shell, or run satelle machine tools in the folder of this factory on that machine"
		m.waits("sto_1", "no machine can do it: its machine check has not passed: "+lack)
		m.lacking(lack)
		if n := len(m.did("sto_1", engine.OpStarted)); n != 0 {
			t.Errorf("the script was started %d times without its tool", n)
		}
		m.equips(t.Context(), func(said string) { t.Errorf("it says %s", said) }, func(do func()) { do() })
		if n := asked.Load(); n != 0 || exists(m.toolsDir()) {
			t.Errorf("a machine that no script started asked %d times for the tool, or made a folder for it", n)
		}
		m.gets("quill", "1.2")
		m.until("the script runs with its tool", func() bool { return m.ended("sto_1") })
		now, err := m.Status(t.Context())
		must(t, err)
		if len(now.Lacks)+len(now.Unpassed) != 0 {
			t.Errorf("status still names %+v and %+v", now.Lacks, now.Unpassed)
		}
	})
}

const (
	forOne    = "secrets = [\"ONE\"]\n"
	forEither = "secrets = [\"NONE\", \"ONE\"]\n"
	hasNone   = "[secrets.NONE]\ncommand = \"none\"\n"
	readsNone = "#!/bin/sh\nexit 4\n"
	plainWork = "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"
)

func TestAToolOfASecretIsAskedForOnlyWhereTheSecretCanBeRead(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, map[string]string{
			toolsFile:                listOf("quill", "1.2") + forEither,
			configFile:               hasOne + hasNone,
			"workflows/small.toml":   usesOne,
			"workflows/plain.toml":   plainWork,
			"workflows/guarded.toml": strings.Replace(guarded, "\"small\"", "\"guarded\"", 1),
			"workflows/rules.toml":   cleanly + forOne,
			"scripts/one":            "#!/bin/sh\n" + readsOne,
			"scripts/none":           readsNone,
			"scripts/use":            "#!/bin/sh\nquill\n",
			"scripts/make":           sameMade,
			"scripts/clean":          "#!/bin/sh\nquill\n",
		})
		m.upstream("origin", "main")
		m.serve()
		m.raise("sto_step")
		m.raiseAs("sto_gate", "child", "guarded")
		held := func(why, plain string) {
			t.Helper()
			m.lacking("secret ONE: " + why)
			m.waits("sto_step", nobody+"it has not got secret ONE: "+why)
			m.waits("sto_gate", nobody+"it has not got secret ONE: "+why)
			m.raiseAs(plain, "child", "plain")
			m.until("a story without the secret ends", func() bool { return m.ended(plain) })
			if step, gate := len(m.did("sto_step", engine.OpStarted)), len(m.did("sto_gate", engine.OpStarted)); step+gate != 0 {
				t.Errorf("the step was started %d times, and that of the gate %d times", step, gate)
			}
		}
		held("secret ONE cannot be read: one ended with exit status 3", "sto_plain1")
		if c := m.checkNow(); c.State != cloud.CheckPassed || strings.Contains(fmt.Sprintf("%+v", c), "quill") {
			t.Errorf("a machine that cannot read the secret is asked for its tool: %+v", c)
		}
		now, err := m.Status(t.Context())
		must(t, err)
		if strings.Contains(fmt.Sprintf("%+v", now), "quill") {
			t.Errorf("status names a tool that the machine has no use for: %+v", now)
		}

		write(t, m.vaultOne(), "a-value-of-one-4717\n")
		m.able.ages(secretOf("ONE"))
		held("secret ONE cannot be used here: tool quill 1.2: quill is not on the PATH; install quill 1.2 from https://tools.example/quill on the PATH of its login shell, or run satelle machine tools in the folder of this factory on that machine", "sto_plain2")

		m.gets("quill", "1.2")
		m.able.ages(secretOf("ONE"))
		m.until("the step and the gate run with the tool", func() bool { return m.ended("sto_step") && m.ended("sto_gate") })
	})
}

func TestAStoryWaitsForTheToolOfItsWorkflowWhileOthersEnd(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, map[string]string{toolsFile: listOf("quill", "1.2") + "workflows = [\"plain\"]\n", "workflows/plain.toml": plainWork})
		m.serve()
		m.raiseAs("sto_needs", "child", "plain")
		m.raise("sto_other")
		const lack = "tool quill 1.2: quill is not on the PATH; it is for workflow plain; install quill 1.2 from https://tools.example/quill on the PATH of its login shell, or run satelle machine tools in the folder of this factory on that machine"
		m.waits("sto_needs", nobody+"it has not got "+lack)
		m.lacking(lack)
		m.until("the story of the other workflow ends", func() bool { return m.ended("sto_other") })
		now, err := m.Status(t.Context())
		must(t, err)
		if len(now.Unpassed) != 0 {
			t.Errorf("status says that the machine check has not passed: %+v", now.Unpassed)
		}
		if n := len(m.did("sto_needs", engine.OpStarted)); n != 0 {
			t.Errorf("the step was started %d times without its tool", n)
		}
		m.gets("quill", "1.2")
		m.until("the story ends with its tool", func() bool { return m.ended("sto_needs") })
		m.until("status names nothing that is missing", func() bool {
			now, err := m.Status(t.Context())
			must(t, err)
			return len(now.Lacks)+len(now.Unpassed) == 0
		})
	})
}

func TestTheToolsOfAnAppliedListAreLookedForAtOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, map[string]string{toolsFile: listOf("quill", "1.2")})
		m.gets("quill", "1.2")
		m.serve()
		m.raise("sto_1")
		m.until("the first ends with the first list", func() bool { return m.ended("sto_1") })
		m.put(map[string]string{toolsFile: listOf("quill", "1.3")})
		m.raise("sto_2")
		m.waits("sto_2", "its machine check has not passed: tool quill 1.3: ", "quill --version does not say 1.3: quill 1.2")
		if n := len(m.did("sto_2", engine.OpStarted)); n != 0 {
			t.Errorf("a script was started %d times with the tool of the list before", n)
		}
		m.gets("quill", "1.3")
		m.until("the second ends with the new list", func() bool { return m.ended("sto_2") })
	})
}

func TestAToolThatIsGoneIsLookedForAgainAfterAStepCouldNotRun(t *testing.T) {
	t.Parallel()
	for name, ends := range map[string]string{"the shell does not find it": "quill", "the script says that it cannot": "exit 75"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				m := alone(t, map[string]string{toolsFile: listOf("quill", "1.2"), "scripts/small": "#!/bin/sh\nrm \"$SATELLE_FACTORY/.satelle/runtime/tools/bin/quill\"\n" + ends + "\n"})
				m.gets("quill", "1.2")
				m.serve()
				m.raise("sto_1")
				m.lacking("tool quill 1.2: quill is not on the PATH")
				m.raise("sto_2")
				m.waits("sto_2", "its machine check has not passed: tool quill 1.2: quill is not on the PATH")
				if first, second := len(m.did("sto_1", engine.OpStarted)), len(m.did("sto_2", engine.OpStarted)); first != 1 || second != 0 {
					t.Errorf("the script that took the tool away was started %d times, and the next %d times", first, second)
				}
			})
		})
	}
}
