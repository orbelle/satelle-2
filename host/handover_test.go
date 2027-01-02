package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	takes = "#!/bin/sh\ntest \"$*\" = \"version --takes\" && echo 1 2 || echo satelle 2.9.2\n"
	works = "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"last\"\n[steps.last]\nend = true\n"
	coder = "[agents.coder]\nprogram = \"claude\"\nmodel = \"coder\"\nfamily = \"one\"\nlimit = \"5m\"\n"
)

func alone(t *testing.T, files map[string]string) *member {
	t.Helper()
	w := newSmall(t)
	w.put(files)
	return &member{trial: w, stop: func() {}}
}

func (w *trial) put(files map[string]string) {
	w.t.Helper()
	for name, text := range files {
		path := filepath.Join(w.Root, folder, name)
		write(w.t, path, text)
		if strings.HasPrefix(name, "scripts/") {
			must(w.t, os.Chmod(path, 0o755))
		}
	}
	git(w.t, w.Root, "add", "--all")
	git(w.t, w.Root, "commit", "--quiet", "--allow-empty", "-m", "Put")
	w.apply()
}

func agentWork(more ...string) map[string]string {
	files := map[string]string{"workflows/small.toml": works, "skills/do.md": "Do it.\n", agentsFile: coder}
	for i := 0; i < len(more); i += 2 {
		files[more[i]] = more[i+1]
	}
	return files
}

func (w *trial) paused(id string) (goOn func()) {
	w.t.Helper()
	file := filepath.Join(os.Getenv("STAGE"), "pause-"+id)
	write(w.t, file, "")
	earlier.Store(id, len(allBegan(id)))
	w.t.Cleanup(func() { os.Remove(file) })
	return func() { must(w.t, os.Remove(file)) }
}

var earlier sync.Map

func began(id string) []int {
	n, _ := earlier.LoadOrStore(id, 0)
	return allBegan(id)[n.(int):]
}

func allBegan(id string) (pids []int) {
	data, _ := os.ReadFile(filepath.Join(os.Getenv("STAGE"), "notes"))
	for line := range strings.Lines(string(data)) {
		pid := 0
		if n, _ := fmt.Sscanf(line, "begin "+id+" claude %d", &pid); n == 1 {
			pids = append(pids, pid)
		}
	}
	return pids
}

func dead(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	_, state, _ := strings.Cut(string(data), ") ")
	return err != nil || strings.HasPrefix(state, "Z")
}

func keeperOf(pid int) (parent int) {
	data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	_, said, _ := strings.Cut(string(data), ") ")
	fmt.Sscanf(said, "%s %d", new(string), &parent)
	return parent
}

func (m *member) atWork(id string) (pid int) {
	m.t.Helper()
	n := len(began(id))
	m.until("an agent works on "+id, func() bool { return len(began(id)) != 0 })
	return began(id)[max(n, 1)-1]
}

func (m *member) leavesFor(what string) error {
	m.t.Helper()
	var err error
	m.until(what, func() bool {
		select {
		case err = <-m.over:
			return true
		default:
			return false
		}
	})
	return err
}

func (m *member) handsOver() handover {
	m.t.Helper()
	m.replace()
	if err := m.leavesFor("serve goes on as the new program"); !errors.As(err, new(Replaced)) {
		m.t.Fatalf("serve ended with %v\n%s", err, m.said.String())
	}
	return m.handed()
}

func (m *member) handed() (r handover) {
	m.t.Helper()
	must(m.t, json.Unmarshal([]byte(read(m.t, m.runtime(), handedFile)), &r))
	return r
}

func (m *member) rewrite(r handover) {
	m.t.Helper()
	data, err := json.Marshal(r)
	must(m.t, err)
	must(m.t, writeSynced(m.runtime(handedFile), data))
}

func (m *member) once(id string) {
	m.t.Helper()
	m.until(id+" ends", func() bool { return m.ended(id) })
	if n := m.trial.counts(id); m.starts(id, "first") != 1 || n[engine.OpLapsed] != 0 {
		m.t.Errorf("the first step of %s was started %d times, and the record is %v\n%s", id, m.starts(id, "first"), n, m.said.String())
	}
}

func (fl *fleet) able(agent string) {
	fl.t.Helper()
	fl.ready()
	fl.hosts[0].until("every host has agent "+agent, func() bool {
		return !slices.ContainsFunc(fl.hosts[0].role.known(), func(h cloud.Host) bool {
			o, ok := fl.hosts[0].offerOf(h)
			return !ok || !slices.Contains(o.Has, agentOf(agent))
		})
	})
}

func TestASessionThatCannotBeTakenOverIsEndedAndTheLogSaysWhy(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(m *member, id string, r handover)
		why    string
	}{
		"another serve": {func(m *member, _ string, r handover) { r.Serve++; m.rewrite(r) }, "another serve started it"},
		"no child":      {func(m *member, _ string, r handover) { r.Work[0].Process.ID = 1 << 28; m.rewrite(r) }, "its process is gone"},
		"closed": {func(m *member, id string, _ handover) {
			must(m.t, m.Book.Lapse(id, worker, "somebody else closed it", satelle))
		}, "its attempt is no longer open"},
		"unread": {func(m *member, _ string, _ handover) { write(m.t, m.runtime(handedFile), "{") }, "cannot be read"},
		"form":   {func(m *member, _ string, r handover) { r.Form = 3; m.rewrite(r) }, "it is of form 3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				id := "sto_not" + strings.ReplaceAll(name, " ", "")
				m := alone(t, agentWork())
				goOn := m.paused(id)
				m.serveNext(takes)
				m.raise(id)
				pid := m.atWork(id)
				r := m.handsOver()
				c.change(m, id, r)
				m.serveNext(takes)
				want := c.why
				if name != "unread" && name != "form" {
					want = "the session of " + id + " at first, attempt 1, is not taken over: " + want
				}
				m.says(want)
				m.until("the old agent has ended", func() bool { return dead(pid) })
				m.until("the work is started again", func() bool { return len(began(id)) == 2 })
				goOn()
				m.until("the story ends", func() bool { return m.ended(id) })
				if n := m.trial.counts(id); n[engine.OpLapsed] != 1 || m.starts(id, "first") != 2 {
					t.Errorf("the record is %v", n)
				}
				if exists(m.runtime(handedFile)) {
					t.Error("the record of the change is still there")
				}
			})
		})
	}
}

func TestWorkOfTheFormBeforeIsTakenOverAndEndedByItsGroup(t *testing.T) {
	testutil.OnTheRealClock(t, "it kills, starts or times real processes")
	at := t.TempDir()
	m := alone(t, map[string]string{"scripts/small": "#!/bin/sh\ntouch " + at + "/begun\nexec sleep 300\n"})
	m.serveNext(takes)
	m.raise("sto_form")
	m.until("the step runs", func() bool { return exists(filepath.Join(at, "begun")) })
	r := m.handsOver()
	before := exec.Command("sh", "-c", "sleep 300 & echo $! > "+at+"/part; mv "+at+"/part "+at+"/child; wait")
	before.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, before.Start())
	pid := before.Process.Pid
	t.Cleanup(func() { syscall.Kill(-pid, syscall.SIGKILL) })
	m.until("it has started a program", func() bool { return exists(filepath.Join(at, "child")) })
	child := pidsIn(t, filepath.Join(at, "child"))
	p := r.Work[0].Process
	p.ID, p.File = pid, m.runtime("running", ofScript+"-"+newUUID())
	must(t, writeFile(p.File, fmt.Sprintf("%d\n%s\n", pid, beganAt(pid))))
	r.Form = Before
	m.rewrite(r)
	m.serveNext(takes)
	m.until("the record is taken", func() bool { return !exists(m.runtime(handedFile)) })
	if strings.Contains(m.said.String(), "is not taken over") || dead(pid) || dead(child[0]) || m.starts("sto_form", "first") != 1 {
		t.Fatalf("it is not taken over\n%s", m.said.String())
	}
	m.stop()
	if !dead(pid) || !allDead(child) {
		t.Error("something of its group is left")
	}
}

func TestTheLimitOfASessionIsNotBegunAgainByAChange(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, agentWork(agentsFile, strings.Replace(coder, "5m", "40s", 1), machinesFile, "max_stories = -1\n"))
		id, beside := "sto_limit", "sto_limitbeside"
		m.paused(id)
		goOn := m.paused(beside)
		m.leftDynamic(2, nil, time.Now())
		m.serveNext(takes)
		m.raise(id)
		pid := m.atWork(id)
		m.raise(beside)
		m.atWork(beside)
		keeper := keeperOf(pid)
		time.Sleep(15 * time.Second)
		first := m.handsOver()
		m.serveNext(takes)
		goOn()
		m.until("the other session ends", func() bool { return m.ended(beside) })
		second := m.handsOver()
		last := time.Now()
		m.serveNext(takes)
		if a, b := first.Work[0].Process, second.Work[0].Process; !a.Deadline.Equal(b.Deadline) || a.ID != keeper || b.ID != keeper {
			t.Errorf("the limit was %v and is %v", a.Deadline, b.Deadline)
		}
		m.until("the session ends", func() bool { return m.trial.counts(id)[engine.OpFinished] != 0 })
		if l := m.kept(); l.Number != 1 || l.Fewer == nil || !strings.Contains(l.Why, id+" ran out of the limit of 40s of one session of step first") {
			t.Errorf("what ran beside it before the changes is forgotten: %+v", l)
		}
		at := map[string]time.Time{}
		for _, e := range m.events0() {
			if e.Subject != id || at[e.Operation] != (time.Time{}) {
				continue
			}
			when, err := time.Parse(time.RFC3339Nano, e.At)
			must(t, err)
			at[e.Operation] = when
			if e.Operation == engine.OpFinished && !strings.Contains(e.Evidence, "the limit of 40s for one session ran out") {
				t.Errorf("the session ended as %s", e.Evidence)
			}
		}
		if took := at[engine.OpFinished].Sub(at[engine.OpStarted]); took < 39*time.Second || !at[engine.OpFinished].Before(last.Add(40*time.Second)) {
			t.Errorf("the session took %s, and ended at %s, and the last change was at %s", took, at[engine.OpFinished], last)
		}
		if !dead(pid) || (group{id: pid}).alive() {
			t.Error("a process of the session is left")
		}
	})
}

func TestASecretCutByTheChangeIsHidden(t *testing.T) {
	virtually(t, func(t *testing.T) {
		bin, stage := t.TempDir(), t.TempDir()
		const half, rest = "first-half-4711", "second-half-0815"
		write(t, filepath.Join(bin, "claude"), `#!/bin/sh
cat > /dev/null
test -n "${SATELLE_ITEM:-}" || { echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'; exit; }
printf '{"type":"note","pad":"'
head -c 100000 /dev/zero | tr '\0' y
printf %s `+half+`
touch `+stage+`/half
`+awaits(stage+"/open")+`echo '`+rest+`"}'
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"it was `+half+rest+`"}}'
`)
		must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		conceal(half + rest)
		m := alone(t, agentWork())
		m.serveNext(takes)
		m.raise("sto_cut")
		m.until("half of it is said", func() bool { return exists(filepath.Join(stage, "half")) })
		r := m.handsOver()
		if text := read(t, m.runtime(), handedFile); strings.Contains(text, half) || strings.Contains(text, rest) || strings.Contains(text, "yyyy") {
			t.Error("the record holds what an agent said")
		}
		if n := len(r.Work[0].Process.Rests[0]); n < 2 {
			t.Errorf("the unfinished line is in %d pipes", n)
		}
		concealed.Lock()
		concealed.values = slices.DeleteFunc(concealed.values, func(v string) bool { return v == half+rest })
		concealed.Unlock()
		m.serveNext(takes)
		write(t, filepath.Join(stage, "open"), "")
		m.once("sto_cut")
		said := read(t, m.sessionDir(r.Work[0].Session), "output.log")
		if strings.Contains(said, half) || strings.Contains(said, rest) || !strings.Contains(said, strings.Repeat("y", 100000)+hidden+`"}`) {
			t.Errorf("the log holds %d bytes, and hides nothing or lost something", len(said))
		}
		for _, e := range m.events0() {
			if strings.Contains(e.Evidence, half) {
				t.Errorf("the ledger holds %s", e.Evidence)
			}
		}
	})
}

func TestACommandThatGoesOnUnderTheNewProgramKeepsGhSignedInUntilItEnds(t *testing.T) {
	virtually(t, func(t *testing.T) {
		const token = "the-token-for-git-1618"
		s, stage := memorySite(t), t.TempDir()
		givesGh(t, token, "https://git.example.com/team/factory.git")
		m := s.lone(map[string]string{"scripts/small": "#!/bin/sh\nset -e\nprintf %s \"$GH_CONFIG_DIR\" > " + stage + "/part\nmv " + stage + "/part " + stage + "/folder\n" + awaits(stage+"/open") +
			"gh auth token --hostname git.example.com > " + stage + "/given\n"}, begun{})
		m.remote("")
		left, err := m.signsGhIn()
		must(t, err)
		another := &Factory{Root: t.TempDir()}
		another.role.started = true
		others, err := another.signsGhIn()
		must(t, err)
		t.Cleanup(func() { os.RemoveAll(left); os.RemoveAll(others) })
		m.serveNext(takes)
		m.raise("sto_gh")
		m.until("the step runs", func() bool { return exists(filepath.Join(stage, "folder")) })
		folder := read(t, stage, "folder")
		if exists(left) || !exists(others) || folder == left || !exists(folder) {
			t.Errorf("what a serve that was killed left is there: %v; that of another factory: %v; that of the step: %v", exists(left), exists(others), exists(folder))
		}
		m.handsOver()
		if strings.Contains(read(t, m.runtime(), handedFile), token) {
			t.Error("the record of the change holds the token")
		}
		m.serveNext(takes)
		m.until("the record is taken", func() bool { return !exists(m.runtime(handedFile)) })
		m.checksEnd()
		write(t, filepath.Join(stage, "open"), "")
		m.once("sto_gh")
		if got := read(t, stage, "given"); got != token+"\n" {
			t.Errorf("gh has %q", got)
		}
		m.until("the sign-in of the step is gone", func() bool { return !exists(folder) })
		for _, e := range m.events0() {
			if strings.Contains(e.Evidence, token) {
				t.Errorf("the ledger holds %s", e.Evidence)
			}
		}
	})
}

func (m *member) nothingIsLeft(pid int) {
	m.t.Helper()
	if !dead(pid) || (group{id: pid}).alive() {
		m.t.Errorf("process %d is left\n%s", pid, m.said.String())
	}
	if exists(m.runtime(handedFile)) {
		m.t.Error("the record of the change is still there")
	}
}

func TestASignalAfterTheHandOverEndsWhatRuns(t *testing.T) {
	t.Parallel()
	for at, says := range map[string]string{"inside": "what runs is handed over to", "before": "serve goes on as satelle", "after": ""} {
		cut := func(m *member) {
			m.t.Helper()
			m.hears = func(said string) {
				if says != "" && strings.Contains(said, says) {
					m.cancel()
				}
			}
			m.replace()
			err := m.leavesFor("serve ends")
			if says == "" {
				if !errors.As(err, new(Replaced)) {
					m.t.Fatalf("serve ended with %v", err)
				}
				err = m.GiveUp()
			}
			if err != nil {
				m.t.Errorf("serve ends with %v", err)
			}
		}
		t.Run(at+" on the prime", func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				m := alone(t, agentWork())
				id := "sto_signal" + at
				m.paused(id)
				m.serveNext(takes)
				m.raise(id)
				pid := m.atWork(id)
				cut(m)
				m.nothingIsLeft(pid)
				if n := m.trial.counts(id); n[engine.OpLapsed] != 1 || n[engine.OpStarted] != 1 {
					t.Errorf("the record is %v", n)
				}
			})
		})
		t.Run(at+" on a host that stands by", func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				s := memorySite(t)
				s.hands, s.grace = true, noGrace
				fl := s.fleet(2, "", map[string]string{"small.toml": works, "../skills/do.md": "Do it.\n", "../agents.toml": coder}, nil)
				a, b := fl.hosts[0], fl.hosts[1]
				fl.able("coder")
				one, two := "sto_sig1"+at, "sto_sig2"+at
				a.paused(one)
				a.paused(two)
				a.raise(one)
				a.atWork(one)
				a.raise(two)
				pid := a.atWork(two)
				cut(b)
				b.nothingIsLeft(pid)
				if says == "" {
					s.memory.LeasesEnd(2)
				}
				a.until("the attempt has lapsed", func() bool { return len(a.did(two, engine.OpLapsed)) != 0 })
				if n := len(a.did(two, engine.OpLapsed)); n != 1 {
					t.Errorf("the attempt lapsed %d times", n)
				}
			})
		})
	}
}

func TestAnExecThatFailsEndsWhatRuns(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, agentWork())
		m.paused("sto_exec")
		m.serveNext(takes)
		m.raise("sto_exec")
		pid := m.atWork("sto_exec")
		m.handsOver()
		nothing := filepath.Join(t.TempDir(), "nothing")
		write(t, nothing, "\x7fELF, and no program")
		holds(t, GoOn(Replaced{nothing}, []string{nothing}, nil, []*Factory{m.Factory}), nothing+" cannot be started")
		if about, err := os.Stat(nothing); err != nil || about.Mode() != 0o644 {
			t.Errorf("the mode of the program is %v, %v", about.Mode(), err)
		}
		m.nothingIsLeft(pid)
		if n := m.trial.counts("sto_exec"); n[engine.OpLapsed] != 1 || n[engine.OpStarted] != 1 {
			t.Errorf("the record is %v", n)
		}
	})
}

func TestWhatHasNotStartedYetDoesNotHoldTheChangeUp(t *testing.T) {
	testutil.OnTheRealClock(t, "the script of a secret, of the pool or of a check is held")
	stage := t.TempDir()
	m := alone(t, map[string]string{
		configFile:             "name = \"trial\"\n[machine]\n[secrets.ONE]\ncommand = \"one\"\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nsecrets = [\"ONE\"]\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nsecrets = [\"ONE\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"scripts/one":          "#!/bin/sh\ntouch " + stage + "/asked\nwhile [ ! -e " + stage + "/open ]; do sleep 0.1; done\necho the-value-of-one-5512\n",
		"scripts/small":        "#!/bin/sh\necho ran >> " + stage + "/ran\n",
	})
	m.serveNext(takes)
	m.raise("sto_1")
	m.until("the secret is asked for", func() bool { return exists(filepath.Join(stage, "asked")) })
	if r := m.handsOver(); len(r.Work) != 1 || r.Work[0].Phase != toStart || r.Work[0].Process != nil {
		t.Errorf("%+v was handed over", r.Work)
	}
	m.serveNext(takes)
	write(t, filepath.Join(stage, "open"), "")
	m.once("sto_1")
	if got := read(t, stage, "ran"); got != "ran\n" {
		t.Errorf("the step ran as %q", got)
	}
}

func TestAPushThatHangsDoesNotHoldTheChangeUp(t *testing.T) {
	testutil.OnTheRealClock(t, "a git process is held or stopped while it runs")
	s := newSite(t, cloudtest.Migrated(t))
	s.hands = true
	fl := s.fleet(2, "", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a := fl.hosts[0]
	fl.ready()
	a.raise("sto_1")
	a.until("the step runs", func() bool { return exists(filepath.Join(fl.stage, "sto_1")) })
	slow := filepath.Join(fl.stage, "slow")
	write(t, slow, "#!/bin/sh\ntouch "+fl.stage+"/pushed\nwhile [ ! -e "+fl.stage+"/push ]; do sleep 0.1; done\nexec git-receive-pack \"$@\"\n")
	must(t, os.Chmod(slow, 0o755))
	git(t, a.child, "config", "remote.origin.receivepack", slow)
	write(t, filepath.Join(fl.stage, "open-sto_1"), "")
	a.until("a push hangs", func() bool { return exists(filepath.Join(fl.stage, "pushed")) })
	a.handsOver()
	if n := a.trial.counts("sto_1")[engine.OpFinished]; n != 1 {
		t.Errorf("%d results are recorded", n)
	}
	write(t, filepath.Join(fl.stage, "push"), "")
	a.serveNext(takes)
	a.once("sto_1")
}

func TestANewProgramKnowsAtOnceWhatItsHostHas(t *testing.T) {
	t.Parallel()
	for _, prime := range []bool{true, false} {
		for _, busy := range []bool{true, false} {
			t.Run(fmt.Sprintf("prime %v, busy %v", prime, busy), func(t *testing.T) {
				t.Parallel()
				virtually(t, func(t *testing.T) {
					s := memorySite(t)
					s.hands = true
					fl := s.fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n[checks.\"a database\"]\nscript = \"fit\"\nsteps = { small = [\"first\"] }\n",
						map[string]string{"small.toml": works, "../skills/do.md": "Do it.\n", "../agents.toml": coder},
						map[string]string{"one": "echo asked >> $PWD/../asked\necho a-value-of-one-4712\n", "fit": "echo a database of version 17\n"})
					fl.able("coder")
					a, m := fl.hosts[0], fl.hosts[1]
					if prime {
						m = a
					}
					ids := []string{fmt.Sprintf("sto_know1%v", prime), fmt.Sprintf("sto_know2%v", prime)}
					if busy {
						for _, id := range ids {
							a.paused(id)
							a.raise(id)
							a.atWork(id)
						}
					}
					m.until("its check passes and it has the secret", func() bool {
						return m.checkNow().State == cloud.CheckPassed && slices.Contains(m.able.offer(nil).Has, secretOf("ONE")) && slices.Contains(m.able.offer(nil).Has, "check a database")
					})
					before := m.able.offer(nil)
					asked := read(t, filepath.Dir(m.Root), "asked")
					load, err := json.Marshal(cloud.Load{Number: 1, Most: 1, Why: "it is so"})
					must(t, err)
					if r := m.handsOver(); (len(r.Work) != 0) != busy {
						t.Fatalf("%+v was handed over", r.Work)
					}
					must(t, writeFile(m.runtime(loadFile), string(load)))
					f, err := Open(m.Root)
					must(t, err)
					defer f.Close()
					held, err := f.lock()
					must(t, err)
					defer held.Close()
					r, mine, err := f.handedOver()
					if !mine || err != nil {
						t.Fatalf("the record is another's: %v", err)
					}
					j, err := f.joined()
					must(t, err)
					f.role.set(true, true, 0, time.Time{})
					f.role.know(j.Hosts)
					ctx, cancel := context.WithCancel(t.Context())
					_, err = f.shift(ctx, strings.TrimSuffix(m.next, ".next"), "satelle 2.9.2", func(string) {})
					must(t, err)
					f.takeOver(ctx, r, mine, nil, func(string) {})
					o, ok := offered(cloud.Host{Offer: f.offer(t.Context())})
					if o.Check.State != cloud.CheckPassed || len(o.Check.Parts) == 0 {
						t.Errorf("after the change of its program its check is %+v", o.Check)
					}
					if p := partOf(t, o.Check, "a database"); !p.Passed || p.Why != "a database of version 17" {
						t.Errorf("after the change of its program the named check is %+v", p)
					}
					if !ok || o.Items != before.Items || o.Load == nil || o.Load.Why != "it is so" || !slices.Equal(o.Has, before.Has) || !maps.Equal(o.Lacks, before.Lacks) ||
						!slices.Contains(o.Has, agentOf("coder")) || !slices.Contains(o.Has, secretOf("ONE")) {
						t.Errorf("the host offers %+v and not %+v", o, before)
					}
					if got := read(t, filepath.Dir(m.Root), "asked"); got != asked {
						t.Error("the secret was asked for again")
					}
					cancel()
					f.share.stop()
					must(t, f.giveUp())
				})
			})
		}
	}
}

func TestAResultIsNeverHandedOverTogetherWithItsWork(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	w.checkPasses()
	s := &w.share
	const tasks = 300
	s.mu.Lock()
	for id := range int64(tasks) {
		w.Factory.carry(t.Context(), cloud.Lease{ID: id + 1, Event: uint64(id) + 1}, engine.Action{Item: "sto_none", Visit: 1, Attempt: int(id) + 1, Kind: engine.KindCommand})
	}
	s.mu.Unlock()
	for done, end := 0, time.Now().Add(testutil.Patience); done != tasks; {
		s.mu.Lock()
		done = 0
		for id, one := range s.tasks {
			if one.result == "" {
				continue
			}
			done++
			if slices.ContainsFunc(s.hands, func(h *hand) bool { return h.lease.ID == id }) {
				s.mu.Unlock()
				t.Fatalf("task %d has its result, and its work can still be handed over", id)
			}
		}
		s.mu.Unlock()
		if time.Now().After(end) {
			t.Fatalf("%d of %d tasks have a result", done, tasks)
		}
	}
}

func TestWorkThatTheNextProgramTakesOverGoesOnWhenItYieldsAtOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl, a, b := s.handing("", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": perHost, "look": "test -e made-$SATELLE_ITEM\n"})
		fl.works(a, "sto_1")
		a.sentAll()
		if r := a.handsOver(); len(r.Work) != 1 {
			t.Fatalf("%+v was handed over", r.Work)
		}
		must(t, a.HandBack(t.Context()))
		a.serveNext(takes)
		a.says("it hands over to a machine that comes first")
		b.says("this machine is prime under number")
		time.Sleep(again + 4*every)
		a.opens("sto_1")
		b.once("sto_1")
		fl.begins("sto_1", 1)
	})
}

func TestWorkGoesOnWhileItsMachineMakesItsState(t *testing.T) {
	t.Parallel()
	for name, prime := range map[string]bool{"on a machine that stands by": false, "on the prime, after the lead has moved": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				s := memorySite(t)
				fl, a, b := s.handing("", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": perHost, "look": "test -e made-$SATELLE_ITEM\n"})
				on, leads, id := b, a, "sto_2"
				fl.works(a, "sto_1")
				if prime {
					on, leads, id = a, b, "sto_1"
				} else {
					fl.works(b, "sto_2")
				}
				a.sentAll()
				if r := on.handsOver(); len(r.Work) != 1 {
					t.Fatalf("%+v was handed over", r.Work)
				}
				letGo := on.holdsState("satelle 2.9.2")
				if prime {
					s.passes(time.Minute, a)
					b.says("this machine is prime under number")
				}
				on.serveNext(takes)
				time.Sleep(pastTheLease)
				on.opens(id)
				leads.until("the result of the step counts", func() bool { return len(leads.finished(id, "first")) == 1 })
				if !on.makesState() {
					t.Error("its state is in place already, so this shows nothing")
				}
				letGo()
				leads.once(id)
				fl.begins(id, 1)
				a.opens("sto_1")
			})
		})
	}
}

func TestWhetherASessionHadStartedIsKnownAfterAChangeOfTheProgram(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	for name, c := range map[string]struct{ began, older, want bool }{
		"it had started":                        {true, false, true},
		"it had not started":                    {false, false, false},
		"the earlier program did not record it": {false, true, true},
	} {
		c0 := &child{session: newUUID(), agent: Agent{Program: "claude"}, exited: true, answer: answer{began: c.began}}
		must(t, os.MkdirAll(w.sessionDir(c0.session), 0o755))
		p, err := c0.recorded(w.Factory, &loans{})
		must(t, err)
		text, err := json.Marshal(p)
		must(t, err)
		if c.older {
			text = []byte(strings.Replace(string(text), `"Unbegun":true`, `"Unheard":true`, 1))
		}
		var kept process
		must(t, json.Unmarshal(text, &kept))
		again, err := kept.child(w.Factory)
		must(t, err)
		again.log.Close()
		if again.answer.began != c.want {
			t.Errorf("%s: after the change the session had started: %t", name, again.answer.began)
		}
	}
}
