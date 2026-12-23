package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func stampedProgram(t *testing.T, version string) string {
	t.Helper()
	path := filepath.Join(testutil.TempDir(t), "satelle")
	build := toolchainCommand("go", "build", "-ldflags", release.LDFlags(version, "0123abcd"), "-o", path, "./cmd/satelle")
	build.Dir = repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return path
}

func filesOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		files[e.Name()] = mustRead(t, filepath.Join(dir, e.Name()))
	}
	return files
}

func updating(t *testing.T, program, base string) (string, error) {
	t.Helper()
	cmd := fixtureCommand(t, program, "update")
	cmd.Env = commandEnv(t, "SATELLE_RELEASE_BASE="+base)
	cmd.Dir = testutil.TempDir(t)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestAC1UpdateTakesTheNewestReleaseAndKeepsTheOneBefore(t *testing.T) {
	t.Parallel()
	assets := fixtureRelease(t)
	writeFile(t, filepath.Join(assets.dir, "release.json"), `{"commit": "0123abcd", "version": "v`+assets.version+`", "images": []}`)
	base := serveRelease(t, assets).URL + "/releases"
	old := stampedProgram(t, "2.0.1")
	before := readBytes(t, old)
	dir := filepath.Dir(old)
	program := filepath.Join(dir, "satelle-2")
	if err := os.Rename(old, program); err != nil {
		t.Fatal(err)
	}
	signIn := filepath.Join(commandRoot(t), "env", "home", ".config", "satelle", "sign-ins", "one.json")
	writeFile(t, signIn, `{"server": "https://nowhere.invalid"}`)

	out, err := updating(t, program, base)
	if err != nil || !strings.Contains(out, program+" is now satelle "+assets.version) || !strings.Contains(out, program+".prev") {
		t.Fatalf("AC1: update: %v\n%s", err, out)
	}
	if got, err := fixtureCommand(t, program, "version").Output(); err != nil || strings.TrimSpace(string(got)) != assets.line {
		t.Errorf("AC1: the program says it is %q, %v", got, err)
	}
	if !bytes.Equal(readBytes(t, program+".prev"), before) {
		t.Error("AC1: the program before is not kept")
	}
	if got := mustRead(t, signIn); got != `{"server": "https://nowhere.invalid"}` {
		t.Errorf("AC1: the sign-in is now %s", got)
	}
	files := filesOf(t, dir)
	if len(files) != 2 {
		t.Errorf("AC1: the directory holds %d files", len(files))
	}
	out, err = updating(t, program, base)
	if err != nil || !strings.Contains(out, "nothing is newer than this satelle "+assets.version) {
		t.Errorf("AC1: a second update: %v\n%s", err, out)
	}
	sameFiles(t, dir, files)
}

func sameFiles(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	after := filesOf(t, dir)
	for name, data := range before {
		if after[name] != data {
			t.Errorf("AC1: %s is changed", name)
		}
	}
	if len(after) != len(before) {
		t.Errorf("AC1: the directory holds %d files and not %d", len(after), len(before))
	}
}

func TestAC1AnUpdateThatFailsItsCheckChangesNothing(t *testing.T) {
	t.Parallel()
	assets := fixtureRelease(t)
	asset := release.Asset(fixturePlatform(t))
	writeFile(t, filepath.Join(assets.dir, "release.json"), `{"version": "v`+assets.version+`"}`)
	program := stampedProgram(t, "2.0.1")
	dir := filepath.Dir(program)
	writeFile(t, program+".prev", "the one before that")
	before := filesOf(t, dir)
	for _, c := range []struct {
		name, prefix, want string
		change             func()
	}{
		{"a tampered file", "/tampered", "the checksum of " + asset, func() {}},
		{"a missing sum", "", "SHA256SUMS has no entry for " + asset, func() { writeFile(t, filepath.Join(assets.dir, release.Sums), "0123  install.sh\n") }},
		{"a failed download", "", "404", func() { os.Remove(filepath.Join(assets.dir, release.Sums)) }},
	} {
		c.change()
		out, err := updating(t, program, serveRelease(t, assets).URL+c.prefix+"/releases")
		if err == nil || !strings.Contains(out, c.want) || !strings.Contains(out, "nothing is changed") {
			t.Errorf("AC1: %s: %v\n%s", c.name, err, out)
		}
		sameFiles(t, dir, before)
	}
}

func TestAC5ThePrimeKeepsItsRoleWhileItChangesItsProgram(t *testing.T) {
	t.Parallel()
	prime := install(t)
	server, b := prime.signInService()
	prime.makeFactory()
	other := prime.another()
	other.bin = t.TempDir()
	if err := os.Link(filepath.Join(prime.bin, "satelle"), filepath.Join(other.bin, "satelle")); err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`this machine is prime under number \d+`)
	prime.login(server, b)
	prime.ok("join")
	first := prime.serve()
	prime.until("the first host is prime", func() bool { return named.MatchString(first.log.String()) })
	other.login(server, b)
	other.ok("join")
	second := other.serve()
	other.until("the other stands by", func() bool { return strings.Contains(second.log.String(), "and this machine stands by") })
	prime.story("one")

	if err := os.Rename(stampedProgram(t, "2.9.9"), filepath.Join(prime.bin, "satelle")); err != nil {
		t.Fatal(err)
	}
	prime.until("the new program is prime", func() bool { return len(named.FindAllString(first.log.String(), -1)) == 2 })
	if said := named.FindAllString(first.log.String(), -1); said[0] != said[1] {
		t.Errorf("AC5: the prime took the role again: %v", said)
	}
	if at := prime.finding("serve"); !at.Works || at.What != "serve" {
		t.Errorf("AC5: serve runs another program: %+v", at)
	}
	prime.story("two")
	if said := second.log.String(); named.MatchString(said) || strings.Contains(said, "no machine is prime") {
		t.Errorf("AC5: the other host says\n%s", said)
	}
}

const (
	standIn = `#!/bin/sh
prompt=$(cat)
item=$(printf '%s\n' "$prompt" | sed -n 's/^- item: //p' | tail -n 1)
say() {
	printf '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"%s"}}\n' "$1"
	exit
}
if test -z "$item"; then
	case "$*" in *-HOST*) say ok ;; esac
	exit 1
fi
echo $PPID >> STAGE/$item.step
echo $$ >> STAGE/$item
case $prompt in
*"until it is opened"*)
	while test ! -e STAGE/open; do sleep 0.1; done
	say "it says $(cat STAGE/value)" ;;
*"until all have begun"*) while test ! -e STAGE/go; do sleep 0.1; done ;;
*"until it is ended"*)
	if test $(wc -l < STAGE/$item) = 1; then
		sleep 300 &
		echo $! > STAGE/$item.child
		sleep 300
	fi ;;
esac
say "it is done"
`
	nextProgram = `#!/bin/sh
if test "$1" = serve; then
	at=FACTORY/.satelle/runtime/handed.json
	cp "$at" STAGE/NAME.json
	sed "s/\"ID\": $(cat STAGE/SECOND.step),/\"ID\": 268435456,/" STAGE/NAME.json > "$at"
fi
exec REAL "$@"
`
	secretOfOne = "a-value-of-one-4712"
)

type handedWork struct {
	Item    string
	Visit   int
	Attempt int
	Lease   *cloud.Lease
	Process *struct {
		ID     int
		Output string
	}
}

func ran(t *testing.T, stage, item string) []string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(stage, item))
	return strings.Fields(string(data))
}

func hasEnded(pid string) bool {
	data, err := os.ReadFile("/proc/" + pid + "/stat")
	_, state, _ := strings.Cut(string(data), ") ")
	return err != nil || strings.HasPrefix(state, "Z")
}

func TestAC7BothKindsOfHostChangeTheirProgramWhileAStandInAgentWorks(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("the processes are read from /proc")
	}
	prime := install(t)
	server, b := prime.signInService()
	prime.makeFactory()
	stage := t.TempDir()
	flow := func(name string) string {
		return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\nagent = \"" + name + "\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	}
	agent := func(name, limit string) string {
		return "[agents." + name + "]\nprogram = \"claude\"\nmodel = \"" + name + "\"\nfamily = \"one\"\nlimit = \"" + limit + "\"\nat_once = 1\n"
	}
	rule := func(name string) string {
		return "[[workflows.rule]]\nworkflow = \"" + name + "\"\ncategory = \"" + name + "\"\n"
	}
	at := filepath.Join(prime.factory, ".satelle")
	for name, text := range map[string]string{
		at + "/satelle.toml":               "name = \"trial\"\n[machine]\nitems = 3\n[secrets.ONE]\ncommand = \"one\"\n[repositories.trial]\npath = \".\"\nbranch = \"main\"\nsecrets = [\"ONE\"]\n",
		at + "/workflows/coder-prime.toml": flow("coder-prime"),
		at + "/workflows/coder-other.toml": flow("coder-other"),
		at + "/workflows/goes-prime.toml":  flow("goes-prime"),
		at + "/workflows/goes-other.toml":  flow("goes-other"),
		at + "/workflows/lost-prime.toml":  flow("lost-prime"),
		at + "/workflows/lost-other.toml":  flow("lost-other"),
		at + "/workflows/short-prime.toml": flow("short-prime"),
		at + "/workflows/short-other.toml": flow("short-other"),
		at + "/workflows/rules.toml":       "[gates.neat]\ncommand = \"work\"\n[gates.liked]\nperson = \"reader\"\n" + rule("coder-prime") + rule("coder-other") + rule("goes-prime") + rule("goes-other") + rule("lost-prime") + rule("lost-other") + rule("short-prime") + rule("short-other"),
		at + "/agents.toml":                agent("coder-prime", "5m") + agent("coder-other", "5m") + agent("goes-prime", "10m") + agent("goes-other", "10m") + agent("lost-prime", "5m") + agent("lost-other", "5m") + agent("short-prime", "1m") + agent("short-other", "1m"),
		at + "/skills/do.md":               "Do it.\n",
		at + "/scripts/one":                "#!/bin/sh\ncat STAGE/source\n",
		filepath.Join(stage, "source"):     secretOfOne,
		filepath.Join(stage, "value"):      secretOfOne,
	} {
		writeFile(t, name, strings.ReplaceAll(text, "STAGE", stage))
		if strings.HasPrefix(text, "#!") {
			if err := os.Chmod(name, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	git(t, prime.factory, "add", "--all")
	git(t, prime.factory, "commit", "-q", "-m", "Agents")
	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, prime.home, "clone", "-q", "--bare", prime.factory, bare)
	git(t, prime.factory, "remote", "add", "origin", bare)
	prime.ok("apply")
	other := prime.another()
	git(t, other.factory, "remote", "set-url", "origin", bare)
	other.bin = t.TempDir()
	if err := os.Link(filepath.Join(prime.bin, "satelle"), filepath.Join(other.bin, "satelle")); err != nil {
		t.Fatal(err)
	}
	hosts := map[string]*installed{"prime": prime, "other": other}
	serving := map[string]*program{}
	for _, name := range []string{"prime", "other"} {
		h := hosts[name]
		agents := t.TempDir()
		writeFile(t, filepath.Join(agents, "claude"), strings.NewReplacer("STAGE", stage, "HOST", name).Replace(standIn))
		if err := os.Chmod(filepath.Join(agents, "claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		h.env = append(h.env, "PATH="+agents+":"+filepath.Join(repoRoot(t), "cmd", "satelle", "testdata", "bin")+":"+os.Getenv("PATH"))
		h.login(server, b)
		h.ok("join")
		serving[name] = h.serve()
		h.until("it has its role", func() bool {
			return strings.Contains(serving[name].log.String(), map[string]string{"prime": "this machine is prime", "other": "this machine stands by"}[name])
		})
	}
	prime.until("each host says what it has", func() bool {
		known := prime.status().Joined.Hosts
		return len(known) == 2 && !slices.ContainsFunc(known, func(h cloud.Host) bool {
			return slices.ContainsFunc([]string{"secret ONE", "agent coder-prime", "agent coder-other", "agent goes-prime", "agent goes-other", "agent lost-prime", "agent lost-other", "agent short-prime", "agent short-other"}, func(need string) bool { return !strings.Contains(string(h.Offer), need) })
		})
	})

	workers := map[string]string{}
	raise := func(text, category string) string {
		t.Helper()
		file := filepath.Join(prime.home, "story.toml")
		writeFile(t, file, "title = \"a story\"\ntext = \""+text+"\"\nrepository = \"trial\"\ncategory = \""+category+"\"\n")
		id := prime.raise(file)
		prime.until(id+" is begun", func() bool { return len(ran(t, stage, id)) != 0 })
		for _, l := range prime.status().Runs {
			workers[l.Item] = l.Worker
		}
		return id
	}
	pair := func(text, agent string) map[string]string {
		t.Helper()
		of := map[string]string{"prime": raise(text, agent+"-prime"), "other": raise(text, agent+"-other")}
		if workers[of["prime"]] != "host 1" || workers[of["other"]] != "host 2" {
			t.Fatalf("the work is with %v", workers)
		}
		return of
	}
	goes, lost, ends := pair("until it is opened", "goes"), pair("until it is ended", "lost"), pair("until it is ended", "short")
	if err := os.Remove(filepath.Join(stage, "source")); err != nil {
		t.Fatal(err)
	}
	for name, h := range hosts {
		real := filepath.Join(h.bin, "satelle")
		text := strings.NewReplacer("STAGE", stage, "NAME", name, "SECOND", lost[name], "FACTORY", h.factory, "REAL", real+".real").Replace(nextProgram)
		writeFile(t, real+".next", text)
		if err := errors.Join(os.Chmod(real+".next", 0o755), os.Link(real, real+".real"), os.Rename(real+".next", real)); err != nil {
			t.Fatal(err)
		}
	}
	for name, h := range hosts {
		h.until("the new program says what it does not take over", func() bool {
			return strings.Contains(serving[name].log.String(), "the session of "+lost[name]+" at first, attempt 1, is not taken over: its process is gone")
		})
		var handed struct{ Work []handedWork }
		text := mustRead(t, filepath.Join(stage, name+".json"))
		if err := json.Unmarshal([]byte(text), &handed); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, secretOfOne) {
			t.Errorf("AC4: the record of %s holds a secret", name)
		}
		if len(handed.Work) != 3 {
			t.Errorf("AC3: %s handed over\n%s", name, text)
		}
		for _, w := range handed.Work {
			if !slices.Contains([]string{goes[name], lost[name], ends[name]}, w.Item) || w.Visit != 1 || w.Attempt != 1 || w.Process == nil ||
				ran(t, stage, w.Item+".step")[0] != strconv.Itoa(w.Process.ID) || w.Process.Output == "" || (w.Lease == nil) != (name == "prime") {
				t.Errorf("AC3: %s handed over %+v", name, w)
			}
		}
	}

	quick := pair("until all have begun", "coder")
	writeFile(t, filepath.Join(stage, "go"), "")
	ended := func(id string) bool {
		return regexp.MustCompile(id + `\s+\S+\s+last`).MatchString(prime.ok("story", "ls"))
	}
	for name := range hosts {
		prime.until("new work is done on "+name, func() bool { return ended(quick[name]) })
		if pid := ran(t, stage, goes[name])[0]; hasEnded(pid) || ended(goes[name]) {
			t.Errorf("AC2: the first agent of %s has ended", name)
		}
	}
	for name := range hosts {
		prime.until("what lost its session is done on "+name, func() bool { return ended(lost[name]) })
		prime.until("the session at its limit has ended on "+name, func() bool {
			return slices.ContainsFunc(prime.kept(), func(e ledger.Event) bool { return e.Subject == ends[name] && e.Operation == engine.OpFinished })
		})
	}
	writeFile(t, filepath.Join(stage, "open"), "")
	for name := range hosts {
		prime.until("the first agent of "+name+" is done", func() bool { return ended(goes[name]) })
	}

	did, when := map[string]int{}, map[string]time.Time{}
	for _, e := range prime.kept() {
		if strings.Contains(e.Evidence, secretOfOne) {
			t.Errorf("AC4: the ledger holds %s", e.Evidence)
		}
		key := e.Subject + " " + e.Operation
		if did[key]++; did[key] == 1 {
			at, err := time.Parse(time.RFC3339Nano, e.At)
			if err != nil {
				t.Fatal(err)
			}
			when[key] = at
			if e.Operation == engine.OpFinished && (e.Subject == ends["prime"] || e.Subject == ends["other"]) && !strings.Contains(e.Evidence, "the limit of 1m0s for one session ran out") {
				t.Errorf("AC4: the session ended as %s", e.Evidence)
			}
			if e.Operation == engine.OpFinished && (e.Subject == goes["prime"] || e.Subject == goes["other"]) && !strings.Contains(e.Evidence, "it says [hidden]") {
				t.Errorf("AC1: the result of the first agent is %s", e.Evidence)
			}
		}
	}
	for name, h := range hosts {
		if id := goes[name]; did[id+" "+engine.OpStarted] != 1 || did[id+" "+engine.OpFinished] != 1 || did[id+" "+engine.OpLapsed] != 0 || len(ran(t, stage, id)) != 1 {
			t.Errorf("AC1: %s began the first agent %d times: %v", name, len(ran(t, stage, id)), did)
		}
		if id := lost[name]; did[id+" "+engine.OpStarted] != 2 || did[id+" "+engine.OpLapsed] != 1 || !hasEnded(ran(t, stage, id)[0]) {
			t.Errorf("AC3: the second agent of %s is recorded as %v", name, did)
		}
		id := ends[name]
		if took := when[id+" "+engine.OpFinished].Sub(when[id+" "+engine.OpStarted]); took < 59*time.Second {
			t.Errorf("AC4: the session with a limit took %s on %s", took, name)
		}
		if pid := strings.TrimSpace(mustRead(t, filepath.Join(stage, id+".child"))); !hasEnded(pid) || !hasEnded(ran(t, stage, id)[0]) {
			t.Errorf("AC4: a process of %s is left on %s", id, name)
		}
		hidden := false
		err := filepath.WalkDir(filepath.Join(h.factory, ".satelle", "runtime"), func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			data, _ := os.ReadFile(path)
			if strings.Contains(string(data), secretOfOne) {
				t.Errorf("AC4: %s holds a secret", path)
			}
			hidden = hidden || filepath.Base(path) == "output.log" && strings.Contains(string(data), "it says [hidden]")
			return nil
		})
		if err != nil || !hidden || strings.Contains(serving[name].log.String(), secretOfOne) {
			t.Errorf("AC4: the log of the first agent of %s hides nothing: %v", name, err)
		}
	}
	for _, e := range prime.readBack(b, server) {
		if strings.Contains(e.Evidence, secretOfOne) {
			t.Errorf("AC4: the hub holds %s", e.Evidence)
		}
	}
}
