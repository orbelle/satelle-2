package lead_test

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
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func keeperOf(pid int) (parent int) {
	data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	_, said, _ := strings.Cut(string(data), ") ")
	fmt.Sscanf(said, "%s %d", new(string), &parent)
	return parent
}

func TestASessionThatCannotBeTakenOverIsEndedAndTheLogSaysWhy(t *testing.T) {
	testutil.Beside(t)
	for name, c := range map[string]struct {
		change func(m *hosttest.Member, id string, r factory.Handover)
		why    string
	}{
		"another serve": {func(m *hosttest.Member, _ string, r factory.Handover) { r.Serve++; m.Rewrite(r) }, "another serve started it"},
		"no child":      {func(m *hosttest.Member, _ string, r factory.Handover) { r.Work[0].Process.ID = 1 << 28; m.Rewrite(r) }, "its process is gone"},
		"closed": {func(m *hosttest.Member, id string, _ factory.Handover) {
			hosttest.Must(m.T, m.Book.Lapse(id, factory.Worker, "somebody else closed it", factory.Satelle))
		}, "its attempt is no longer open"},
		"unread": {func(m *hosttest.Member, _ string, _ factory.Handover) {
			hosttest.Write(m.T, m.Runtime(factory.HandedFile), "{")
		}, "cannot be read"},
		"form": {func(m *hosttest.Member, _ string, r factory.Handover) { r.Form = 3; m.Rewrite(r) }, "it is of form 3"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			id := "sto_not" + strings.ReplaceAll(name, " ", "")
			m := hosttest.Alone(t, hosttest.AgentWork())
			goOn := m.Paused(id)
			m.ServeNext(hosttest.Takes)
			m.RaiseAt(id)
			pid := m.AtWork(id)
			r := m.HandsOver()
			c.change(m, id, r)
			m.ServeNext(hosttest.Takes)
			want := c.why
			if name != "unread" && name != "form" {
				want = "the session of " + id + " at first, attempt 1, is not taken over: " + want
			}
			m.Says(want)
			m.Until("the old agent has ended", func() bool { return hosttest.Dead(pid) })
			m.Until("the work is started again", func() bool { return len(hosttest.Began(id)) == 2 })
			goOn()
			m.Until("the story ends", func() bool { return m.Ended(id) })
			if n := m.Trial.Counts(id); n[engine.OpLapsed] != 1 || m.Starts(id, "first") != 2 {
				t.Errorf("the record is %v", n)
			}
			if factory.Exists(m.Runtime(factory.HandedFile)) {
				t.Error("the record of the change is still there")
			}
		})
	}
}

func TestWorkOfTheFormBeforeIsTakenOverAndEndedByItsGroup(t *testing.T) {
	testutil.Beside(t)
	at := t.TempDir()
	m := hosttest.Alone(t, map[string]string{"scripts/small": "#!/bin/sh\ntouch " + at + "/begun\nexec sleep 300\n"})
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_form")
	m.Until("the step runs", func() bool { return factory.Exists(filepath.Join(at, "begun")) })
	r := m.HandsOver()
	before := exec.Command("sh", "-c", "sleep 300 & echo $! > "+at+"/part; mv "+at+"/part "+at+"/child; wait")
	before.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	hosttest.Must(t, before.Start())
	pid := before.Process.Pid
	t.Cleanup(func() { syscall.Kill(-pid, syscall.SIGKILL) })
	m.Until("it has started a program", func() bool { return factory.Exists(filepath.Join(at, "child")) })
	child := hosttest.PidsIn(t, filepath.Join(at, "child"))
	p := r.Work[0].Process
	p.ID, p.File = pid, m.Runtime("running", factory.OfScript+"-"+factory.NewUUID())
	hosttest.Must(t, factory.WriteFile(p.File, fmt.Sprintf("%d\n%s\n", pid, factory.BeganAt(pid))))
	r.Form = factory.Before
	m.Rewrite(r)
	m.ServeNext(hosttest.Takes)
	m.Until("the record is taken", func() bool { return !factory.Exists(m.Runtime(factory.HandedFile)) })
	if strings.Contains(m.Said.String(), "is not taken over") || hosttest.Dead(pid) || hosttest.Dead(child[0]) || m.Starts("sto_form", "first") != 1 {
		t.Fatalf("it is not taken over\n%s", m.Said.String())
	}
	m.Stop()
	if !hosttest.Dead(pid) || !hosttest.AllDead(child) {
		t.Error("something of its group is left")
	}
}

func TestTheLimitOfASessionIsNotBegunAgainByAChange(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, hosttest.AgentWork(factory.AgentsFile, strings.Replace(hosttest.Coder, "5m", "40s", 1), factory.MachinesFile, "max_stories = -1\n"))
	id, beside := "sto_limit", "sto_limitbeside"
	m.Paused(id)
	goOn := m.Paused(beside)
	m.LeftDynamic(2, nil, time.Now())
	m.ServeNext(hosttest.Takes)
	m.RaiseAt(id)
	pid := m.AtWork(id)
	m.RaiseAt(beside)
	m.AtWork(beside)
	keeper := keeperOf(pid)
	time.Sleep(15 * time.Second)
	first := m.HandsOver()
	m.ServeNext(hosttest.Takes)
	goOn()
	m.Until("the other session ends", func() bool { return m.Ended(beside) })
	second := m.HandsOver()
	last := time.Now()
	m.ServeNext(hosttest.Takes)
	if a, b := first.Work[0].Process, second.Work[0].Process; !a.Deadline.Equal(b.Deadline) || a.ID != keeper || b.ID != keeper {
		t.Errorf("the limit was %v and is %v", a.Deadline, b.Deadline)
	}
	m.Until("the session ends", func() bool { return m.Trial.Counts(id)[engine.OpFinished] != 0 })
	if l := m.Kept(); l.Number != 1 || l.Fewer == nil || !strings.Contains(l.Why, id+" ran out of the limit of 40s of one session of step first") {
		t.Errorf("what ran beside it before the changes is forgotten: %+v", l)
	}
	at := map[string]time.Time{}
	for _, e := range m.Events0() {
		if e.Subject != id || at[e.Operation] != (time.Time{}) {
			continue
		}
		when, err := time.Parse(time.RFC3339Nano, e.At)
		hosttest.Must(t, err)
		at[e.Operation] = when
		if e.Operation == engine.OpFinished && !strings.Contains(e.Evidence, "the limit of 40s for one session ran out") {
			t.Errorf("the session ended as %s", e.Evidence)
		}
	}
	if took := at[engine.OpFinished].Sub(at[engine.OpStarted]); took < 39*time.Second || !at[engine.OpFinished].Before(last.Add(40*time.Second)) {
		t.Errorf("the session took %s, and ended at %s, and the last change was at %s", took, at[engine.OpFinished], last)
	}
	if !hosttest.Dead(pid) || (factory.Group{ID: pid}).Alive() {
		t.Error("a process of the session is left")
	}
}

func TestASecretCutByTheChangeIsHidden(t *testing.T) {
	bin, stage := t.TempDir(), t.TempDir()
	const half, rest = "first-half-4711", "second-half-0815"
	hosttest.Write(t, filepath.Join(bin, "claude"), `#!/bin/sh
cat > /dev/null
test -n "${SATELLE_ITEM:-}" || { echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'; exit; }
printf '{"type":"note","pad":"'
head -c 100000 /dev/zero | tr '\0' y
printf %s `+half+`
touch `+stage+`/half
while test ! -e `+stage+`/open; do sleep 0.05; done
echo '`+rest+`"}'
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"it was `+half+rest+`"}}'
`)
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	factory.Conceal(half + rest)
	m := hosttest.Alone(t, hosttest.AgentWork())
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_cut")
	m.Until("half of it is said", func() bool { return factory.Exists(filepath.Join(stage, "half")) })
	r := m.HandsOver()
	if text := hosttest.Read(t, m.Runtime(), factory.HandedFile); strings.Contains(text, half) || strings.Contains(text, rest) || strings.Contains(text, "yyyy") {
		t.Error("the record holds what an agent said")
	}
	if n := len(r.Work[0].Process.Rests[0]); n < 2 {
		t.Errorf("the unfinished line is in %d pipes", n)
	}
	factory.Concealed.Lock()
	factory.Concealed.Values = slices.DeleteFunc(factory.Concealed.Values, func(v string) bool { return v == half+rest })
	factory.Concealed.Unlock()
	m.ServeNext(hosttest.Takes)
	hosttest.Write(t, filepath.Join(stage, "open"), "")
	m.Once("sto_cut")
	said := hosttest.Read(t, m.SessionDir(r.Work[0].Session), "output.log")
	if strings.Contains(said, half) || strings.Contains(said, rest) || !strings.Contains(said, strings.Repeat("y", 100000)+factory.Hidden+`"}`) {
		t.Errorf("the log holds %d bytes, and hides nothing or lost something", len(said))
	}
	for _, e := range m.Events0() {
		if strings.Contains(e.Evidence, half) {
			t.Errorf("the ledger holds %s", e.Evidence)
		}
	}
}

func TestACommandThatGoesOnUnderTheNewProgramKeepsGhSignedInUntilItEnds(t *testing.T) {
	const token = "the-token-for-git-1618"
	s, stage := hosttest.NewSite(t, cloudtest.Migrated(t)), t.TempDir()
	hosttest.GivesGh(t, token, "https://git.example.com/team/factory.git")
	m := s.Lone(map[string]string{"scripts/small": "#!/bin/sh\nset -e\nprintf %s \"$GH_CONFIG_DIR\" > " + stage + "/part\nmv " + stage + "/part " + stage + "/folder\nwhile test ! -e " + stage +
		"/open; do sleep 0.05; done\ngh auth token --hostname git.example.com > " + stage + "/given\n"}, factory.Begun{})
	m.Remote("")
	left, err := m.SignsGhIn()
	hosttest.Must(t, err)
	another := &factory.Factory{Root: t.TempDir()}
	another.Role.Started = true
	others, err := another.SignsGhIn()
	hosttest.Must(t, err)
	t.Cleanup(func() { os.RemoveAll(left); os.RemoveAll(others) })
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_gh")
	m.Until("the step runs", func() bool { return factory.Exists(filepath.Join(stage, "folder")) })
	folder := hosttest.Read(t, stage, "folder")
	if factory.Exists(left) || !factory.Exists(others) || folder == left || !factory.Exists(folder) {
		t.Errorf("what a serve that was killed left is there: %v; that of another factory: %v; that of the step: %v", factory.Exists(left), factory.Exists(others), factory.Exists(folder))
	}
	m.HandsOver()
	if strings.Contains(hosttest.Read(t, m.Runtime(), factory.HandedFile), token) {
		t.Error("the record of the change holds the token")
	}
	m.ServeNext(hosttest.Takes)
	m.Until("the record is taken", func() bool { return !factory.Exists(m.Runtime(factory.HandedFile)) })
	m.ChecksEnd()
	hosttest.Write(t, filepath.Join(stage, "open"), "")
	m.Once("sto_gh")
	if got := hosttest.Read(t, stage, "given"); got != token+"\n" {
		t.Errorf("gh has %q", got)
	}
	m.Until("the sign-in of the step is gone", func() bool { return !factory.Exists(folder) })
	for _, e := range m.Events0() {
		if strings.Contains(e.Evidence, token) {
			t.Errorf("the ledger holds %s", e.Evidence)
		}
	}
}

func TestASignalAfterTheHandOverEndsWhatRuns(t *testing.T) {
	testutil.Beside(t)
	for at, says := range map[string]string{"inside": "what runs is handed over to", "before": "serve goes on as satelle", "after": ""} {
		cut := func(m *hosttest.Member) {
			m.T.Helper()
			m.Hears = func(said string) {
				if says != "" && strings.Contains(said, says) {
					m.Cancel()
				}
			}
			m.Replace()
			err := m.LeavesFor("serve ends")
			if says == "" {
				if !errors.As(err, new(lead.Replaced)) {
					m.T.Fatalf("serve ended with %v", err)
				}
				err = m.GiveUp()
			}
			if err != nil {
				m.T.Errorf("serve ends with %v", err)
			}
		}
		t.Run(at+" on the prime", func(t *testing.T) {
			testutil.Beside(t)
			m := hosttest.Alone(t, hosttest.AgentWork())
			id := "sto_signal" + at
			m.Paused(id)
			m.ServeNext(hosttest.Takes)
			m.RaiseAt(id)
			pid := m.AtWork(id)
			cut(m)
			m.NothingIsLeft(pid)
			if n := m.Trial.Counts(id); n[engine.OpLapsed] != 1 || n[engine.OpStarted] != 1 {
				t.Errorf("the record is %v", n)
			}
		})
		t.Run(at+" on a host that stands by", func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			s.Hands, s.Grace = true, hosttest.NoGrace
			fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.Works, "../skills/do.md": "Do it.\n", "../agents.toml": hosttest.Coder}, nil)
			a, b := fl.Hosts[0], fl.Hosts[1]
			fl.Able("coder")
			one, two := "sto_sig1"+at, "sto_sig2"+at
			a.Paused(one)
			a.Paused(two)
			a.RaiseAt(one)
			a.AtWork(one)
			a.RaiseAt(two)
			pid := a.AtWork(two)
			cut(b)
			b.NothingIsLeft(pid)
			if says == "" {
				cloudtest.Exec(t, s.Owner, "UPDATE cloud.leases SET until = clock_timestamp()", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
			}
			a.Until("the attempt has lapsed", func() bool { return len(a.Did(two, engine.OpLapsed)) != 0 })
			if n := len(a.Did(two, engine.OpLapsed)); n != 1 {
				t.Errorf("the attempt lapsed %d times", n)
			}
		})
	}
}

func TestAnExecThatFailsEndsWhatRuns(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, hosttest.AgentWork())
	m.Paused("sto_exec")
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_exec")
	pid := m.AtWork("sto_exec")
	m.HandsOver()
	nothing := filepath.Join(t.TempDir(), "nothing")
	hosttest.Write(t, nothing, "\x7fELF, and no program")
	hosttest.Holds(t, host.GoOn(lead.Replaced{Program: nothing}, []string{nothing}, nil, []*host.Factory{m.Factory}), nothing+" cannot be started")
	if about, err := os.Stat(nothing); err != nil || about.Mode() != 0o644 {
		t.Errorf("the mode of the program is %v, %v", about.Mode(), err)
	}
	m.NothingIsLeft(pid)
	if n := m.Trial.Counts("sto_exec"); n[engine.OpLapsed] != 1 || n[engine.OpStarted] != 1 {
		t.Errorf("the record is %v", n)
	}
}

func TestWhatHasNotStartedYetDoesNotHoldTheChangeUp(t *testing.T) {
	testutil.Beside(t)
	stage := t.TempDir()
	m := hosttest.Alone(t, map[string]string{
		factory.ConfigFile:     "name = \"trial\"\n[machine]\n[secrets.ONE]\ncommand = \"one\"\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nsecrets = [\"ONE\"]\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\nsecrets = [\"ONE\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"scripts/one":          "#!/bin/sh\ntouch " + stage + "/asked\nwhile [ ! -e " + stage + "/open ]; do sleep 0.1; done\necho the-value-of-one-5512\n",
		"scripts/small":        "#!/bin/sh\necho ran >> " + stage + "/ran\n",
	})
	m.ServeNext(hosttest.Takes)
	m.RaiseAt("sto_1")
	m.Until("the secret is asked for", func() bool { return factory.Exists(filepath.Join(stage, "asked")) })
	if r := m.HandsOver(); len(r.Work) != 1 || r.Work[0].Phase != factory.ToStart || r.Work[0].Process != nil {
		t.Errorf("%+v was handed over", r.Work)
	}
	m.ServeNext(hosttest.Takes)
	hosttest.Write(t, filepath.Join(stage, "open"), "")
	m.Once("sto_1")
	if got := hosttest.Read(t, stage, "ran"); got != "ran\n" {
		t.Errorf("the step ran as %q", got)
	}
}

func TestAPushThatHangsDoesNotHoldTheChangeUp(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Hands = true
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	a := fl.Hosts[0]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the step runs", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_1")) })
	slow := filepath.Join(fl.Folder, "slow")
	hosttest.Write(t, slow, "#!/bin/sh\ntouch "+fl.Folder+"/pushed\nwhile [ ! -e "+fl.Folder+"/push ]; do sleep 0.1; done\nexec git-receive-pack \"$@\"\n")
	hosttest.Must(t, os.Chmod(slow, 0o755))
	hosttest.Git(t, a.Child, "config", "remote.origin.receivepack", slow)
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("a push hangs", func() bool { return factory.Exists(filepath.Join(fl.Folder, "pushed")) })
	a.HandsOver()
	if n := a.Trial.Counts("sto_1")[engine.OpFinished]; n != 1 {
		t.Errorf("%d results are recorded", n)
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "push"), "")
	a.ServeNext(hosttest.Takes)
	a.Once("sto_1")
}

func TestANewProgramKnowsAtOnceWhatItsHostHas(t *testing.T) {
	testutil.Beside(t)
	for _, prime := range []bool{true, false} {
		for _, busy := range []bool{true, false} {
			t.Run(fmt.Sprintf("prime %v, busy %v", prime, busy), func(t *testing.T) {
				testutil.Beside(t)
				s := hosttest.NewSite(t, cloudtest.Migrated(t))
				s.Hands = true
				fl := s.Fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n[checks.\"a database\"]\nscript = \"fit\"\nsteps = { small = [\"first\"] }\n",
					map[string]string{"small.toml": hosttest.Works, "../skills/do.md": "Do it.\n", "../agents.toml": hosttest.Coder},
					map[string]string{"one": "echo asked >> $PWD/../asked\necho a-value-of-one-4712\n", "fit": "echo a database of version 17\n"})
				fl.Able("coder")
				a, m := fl.Hosts[0], fl.Hosts[1]
				if prime {
					m = a
				}
				ids := []string{fmt.Sprintf("sto_know1%v", prime), fmt.Sprintf("sto_know2%v", prime)}
				if busy {
					for _, id := range ids {
						a.Paused(id)
						a.RaiseAt(id)
						a.AtWork(id)
					}
				}
				m.Until("its check passes and it has the secret", func() bool {
					return m.CheckNow().State == cloud.CheckPassed && slices.Contains(m.Able.Offer(nil).Has, factory.SecretOf("ONE")) && slices.Contains(m.Able.Offer(nil).Has, "check a database")
				})
				before := m.Able.Offer(nil)
				asked := hosttest.Read(t, filepath.Dir(m.Root), "asked")
				load, err := json.Marshal(cloud.Load{Number: 1, Most: 1, Why: "it is so"})
				hosttest.Must(t, err)
				if r := m.HandsOver(); (len(r.Work) != 0) != busy {
					t.Fatalf("%+v was handed over", r.Work)
				}
				hosttest.Must(t, factory.WriteFile(m.Runtime(factory.LoadFile), string(load)))
				f, err := host.Open(m.Root)
				hosttest.Must(t, err)
				defer f.Close()
				held, err := f.Lock()
				hosttest.Must(t, err)
				defer held.Close()
				r, mine, err := f.HandedOver()
				if !mine || err != nil {
					t.Fatalf("the record is another's: %v", err)
				}
				j, err := f.Membership()
				hosttest.Must(t, err)
				f.Role.Set(true, true, 0, time.Time{})
				f.Role.Know(j.Hosts)
				ctx, cancel := context.WithCancel(t.Context())
				_, err = f.Shift(ctx, strings.TrimSuffix(m.Next, ".next"), "satelle 2.9.2", func(string) {})
				hosttest.Must(t, err)
				f.TakeOver(ctx, r, mine, nil, func(string) {})
				o, ok := factory.Offered(cloud.Host{Offer: f.Offer(t.Context())})
				if o.Check.State != cloud.CheckPassed || len(o.Check.Parts) == 0 {
					t.Errorf("after the change of its program its check is %+v", o.Check)
				}
				if p := hosttest.PartOf(t, o.Check, "a database"); !p.Passed || p.Why != "a database of version 17" {
					t.Errorf("after the change of its program the named check is %+v", p)
				}
				if !ok || o.Items != before.Items || o.Load == nil || o.Load.Why != "it is so" || !slices.Equal(o.Has, before.Has) || !maps.Equal(o.Lacks, before.Lacks) ||
					!slices.Contains(o.Has, factory.AgentOf("coder")) || !slices.Contains(o.Has, factory.SecretOf("ONE")) {
					t.Errorf("the host offers %+v and not %+v", o, before)
				}
				if got := hosttest.Read(t, filepath.Dir(m.Root), "asked"); got != asked {
					t.Error("the secret was asked for again")
				}
				cancel()
				f.Share.Stop()
				hosttest.Must(t, f.GiveUpHeld())
			})
		}
	}
}

func TestAResultIsNeverHandedOverTogetherWithItsWork(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.CheckPasses()
	s := &w.Share
	const tasks = 300
	s.Mu.Lock()
	for id := range int64(tasks) {
		w.Factory.CarryAction(t.Context(), cloud.Lease{ID: id + 1, Event: uint64(id) + 1}, engine.Action{Item: "sto_none", Visit: 1, Attempt: int(id) + 1, Kind: engine.KindCommand})
	}
	s.Mu.Unlock()
	for done, end := 0, time.Now().Add(testutil.Patience); done != tasks; {
		s.Mu.Lock()
		done = 0
		for id, one := range s.Tasks {
			if one.Result == "" {
				continue
			}
			done++
			if slices.ContainsFunc(s.Hands, func(h *factory.Hand) bool { return h.Lease.ID == id }) {
				s.Mu.Unlock()
				t.Fatalf("task %d has its result, and its work can still be handed over", id)
			}
		}
		s.Mu.Unlock()
		if time.Now().After(end) {
			t.Fatalf("%d of %d tasks have a result", done, tasks)
		}
	}
}

func TestWorkThatTheNextProgramTakesOverGoesOnWhenItYieldsAtOnce(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl, a, b := s.Handing("", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.PerHost, "look": "test -e made-$SATELLE_ITEM\n"})
	fl.Works(a, "sto_1")
	a.SentAll()
	if r := a.HandsOver(); len(r.Work) != 1 {
		t.Fatalf("%+v was handed over", r.Work)
	}
	hosttest.Must(t, a.HandBack(t.Context()))
	a.ServeNext(hosttest.Takes)
	a.Says("it hands over to a machine that comes first")
	b.Says("this machine is prime under number")
	time.Sleep(factory.Again + 4*factory.Every)
	a.Opens("sto_1")
	b.Once("sto_1")
	fl.Begins("sto_1", 1)
}

func TestWorkGoesOnWhileItsMachineMakesItsState(t *testing.T) {
	testutil.Beside(t)
	for name, prime := range map[string]bool{"on a machine that stands by": false, "on the prime, after the lead has moved": true} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl, a, b := s.Handing("", map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen}, map[string]string{"hold": hosttest.PerHost, "look": "test -e made-$SATELLE_ITEM\n"})
			on, leads, id := b, a, "sto_2"
			fl.Works(a, "sto_1")
			if prime {
				on, leads, id = a, b, "sto_1"
			} else {
				fl.Works(b, "sto_2")
			}
			a.SentAll()
			if r := on.HandsOver(); len(r.Work) != 1 {
				t.Fatalf("%+v was handed over", r.Work)
			}
			letGo := on.HoldsState("satelle 2.9.2")
			if prime {
				s.Passes(time.Minute, a)
				b.Says("this machine is prime under number")
			}
			on.ServeNext(hosttest.Takes)
			time.Sleep(pastTheLease)
			on.Opens(id)
			leads.Until("the result of the step counts", func() bool { return len(leads.Finished(id, "first")) == 1 })
			if !on.MakesState() {
				t.Error("its state is in place already, so this shows nothing")
			}
			letGo()
			leads.Once(id)
			fl.Begins(id, 1)
			a.Opens("sto_1")
		})
	}
}

func TestWhetherASessionHadStartedIsKnownAfterAChangeOfTheProgram(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	for name, c := range map[string]struct{ began, older, want bool }{
		"it had started":                        {true, false, true},
		"it had not started":                    {false, false, false},
		"the earlier program did not record it": {false, true, true},
	} {
		c0 := &factory.Child{Session: factory.NewUUID(), Agent: factory.Agent{Program: "claude"}, Exited: true, Answer: factory.Answer{Began: c.began}}
		hosttest.Must(t, os.MkdirAll(w.SessionDir(c0.Session), 0o755))
		p, err := c0.Recorded(w.Base(), &factory.Loans{})
		hosttest.Must(t, err)
		text, err := json.Marshal(p)
		hosttest.Must(t, err)
		if c.older {
			text = []byte(strings.Replace(string(text), `"Unbegun":true`, `"Unheard":true`, 1))
		}
		var kept factory.Process
		hosttest.Must(t, json.Unmarshal(text, &kept))
		again, err := kept.Child(w.Base())
		hosttest.Must(t, err)
		again.Log.Close()
		if again.Answer.Began != c.want {
			t.Errorf("%s: after the change the session had started: %t", name, again.Answer.Began)
		}
	}
}
