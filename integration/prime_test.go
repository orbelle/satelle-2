package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

func (i *installed) signInService() (server string, b *browsertest.Browser) {
	i.t.Helper()
	server, b, startHub := i.serviceOf()
	startHub()
	return server, b
}

func (i *installed) serviceOf() (server string, b *browsertest.Browser, startHub func() *program) {
	i.t.Helper()
	i.db = cloudtest.Empty(i.t)
	issuer := oidctest.New(i.t, "satelle", "provider-secret-1")
	serverAddr, hubAddr := freeAddress(i.t), freeAddress(i.t)
	server, hub := "http://"+serverAddr, "http://"+hubAddr
	hubProgram, serverProgram := i.services(server, hub, issuer)
	i.start(serverProgram("serve", "--addr", serverAddr))
	i.healthy(cloud.ServerName, server)
	b = browsertest.New(i.t, nil)
	cloudtest.SignIn(b, issuer, server, cloudtest.Ann, "/")
	return server, b, func() *program {
		p := i.start(hubProgram("serve", "--addr", hubAddr))
		i.healthy(cloud.HubName, hub)
		return p
	}
}

func (i *installed) serve() *program {
	i.t.Helper()
	cmd := i.command("satelle")("serve")
	cmd.Dir = i.factory
	return i.start(cmd)
}

func (i *installed) another() *installed {
	i.t.Helper()
	home := filepath.Join(i.t.TempDir(), "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		i.t.Fatal(err)
	}
	other := &installed{t: i.t, bin: i.bin, home: home, factory: filepath.Join(home, "trial"), env: []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config")}}
	git(i.t, home, "clone", "-q", i.factory, other.factory)
	return other
}

func (i *installed) prime() (prime cloud.Host, found bool) {
	i.t.Helper()
	for _, h := range i.status().Joined.Hosts {
		if h.Prime {
			return h, true
		}
	}
	return prime, false
}

func TestAPersonsHostIsPrimeWithoutBeingAskedAC8(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	i.login(server, b)
	i.ok("join")
	i.serve()
	i.story("one")
	i.until("the host is prime", func() bool {
		h, found := i.prime()
		return found && h.This && h.Signed == cloud.ByPerson
	})
	if out := i.ok("status"); !regexp.MustCompile(`(?m)^machines\n  \S+\s+prime\s+signed in as a person\s+seen .*this machine`).MatchString(out) || strings.Contains(out, "stand by") {
		t.Errorf("AC6: status says\n%s", out)
	}
	out := i.ok("status")
	page := regexp.MustCompile(`(?m)^this machine: prime\npage (\S+)$`).FindStringSubmatch(out)
	if page == nil {
		t.Fatalf("status does not name the role of this machine and the page of the factory:\n%s", out)
	}
	i.until("the page shows it", func() bool {
		h, _ := i.prime()
		return regexp.MustCompile(`(?s)<span class="badge tone-running">prime</span>.*<dt>Signed in by</dt><dd>[^<(]+ \(person\)</dd><dt>Version</dt><dd><ul class="plain"><li>satelle dev [^<]*dev</li>`).MatchString(b.Open(fmt.Sprintf("%s?open=machine-%d", page[1], h.ID)).Body)
	})
}

func TestAnotherDeviceEndsTheStoryOfAPrimeThatIsKilledAC8(t *testing.T) {
	t.Parallel()
	first := install(t)
	server, b := first.signInService()
	first.makeFactory()
	open := filepath.Join(t.TempDir(), "open")
	scripts := filepath.Join(first.factory, ".satelle", "scripts")
	writeFile(t, filepath.Join(scripts, "hold"), fmt.Sprintf("#!/bin/sh\nwhile [ ! -e %q ]; do sleep 0.1; done\n", open))
	if err := os.Chmod(filepath.Join(scripts, "hold"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(first.factory, ".satelle", "workflows", "small.toml"),
		"name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"work\"\npass = \"second\"\n[steps.second]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n")
	git(t, first.factory, "add", "--all")
	git(t, first.factory, "commit", "-q", "-m", "Hold")
	first.ok("apply")

	hosts := []*installed{first, first.another(), first.another()}
	serving := map[*installed]*program{}
	for _, h := range hosts {
		h.login(server, b, "--device")
		h.ok("join")
		serving[h] = h.serve()
	}
	primeOf := func(among []*installed) (prime *installed) {
		for _, h := range among {
			if at, found := h.prime(); found && at.This {
				if prime != nil {
					t.Fatal("AC2: two hosts are prime")
				}
				prime = h
			}
		}
		return prime
	}
	var prime *installed
	first.until("one of the three is prime", func() bool { prime = primeOf(hosts); return prime != nil })
	others := slices.DeleteFunc(slices.Clone(hosts), func(h *installed) bool { return h == prime })
	file := filepath.Join(t.TempDir(), "story.toml")
	writeFile(t, file, "title = \"held\"\ntext = \"a text\"\n")
	id := prime.raise(file)
	at := func(h *installed, step string) func() bool {
		return func() bool { return regexp.MustCompile(id + `\s+small\s+` + step).MatchString(h.ok("story", "ls")) }
	}
	for _, h := range others {
		h.until("the others know of the story", at(h, "second"))
		name, _ := h.prime()
		for _, act := range [][]string{{"apply"}, {"story", "new", file}, {"story", "revise", id, file}, {"move", id, "last"}, {"answer", id, "g", "yes", "ok"}, {"start", "q"}} {
			if out, err := h.satelle(act...); err == nil || !strings.Contains(out, cloud.NameOf(h.status().Joined.Hosts, name.ID)+" is prime for this factory") {
				t.Errorf("AC6: %v on a host that stands by: %v\n%s", act, err, out)
			}
		}
		for _, read := range [][]string{{"status"}, {"story", "ls"}, {"story", "show", id}, {"log"}} {
			h.ok(read...)
		}
		if out := h.ok("status"); !strings.Contains(out, "signed in as a device") || !strings.Contains(out, "every machine that serves does some of it") {
			t.Errorf("AC6: status says\n%s", out)
		}
	}
	prime.until("the step is under way and sent", func() bool {
		s := prime.status()
		return len(s.Runs) == 1 && s.Joined.Unsent == 0
	})

	killed, _ := prime.prime()
	serving[prime].cmd.Process.Kill()
	serving[prime].cmd.Wait()
	var next *installed
	first.until("another takes over", func() bool { next = primeOf(others); return next != nil })
	var renewed, named time.Time
	for _, h := range next.status().Joined.Hosts {
		if h.This {
			named = h.Seen
		} else if h.ID == killed.ID {
			renewed = h.Seen
		}
	}
	if took := named.Sub(renewed); renewed.IsZero() || took > 2*store.Lease {
		t.Errorf("AC4: by the clock of the hub another took over %s after the last renewal", took)
	}
	next.until("the step is taken up again", func() bool { return len(next.status().Runs) == 1 })
	writeFile(t, open, "")
	next.until("the story ends", at(next, "last"))
	did := map[string]int{}
	for _, e := range next.kept() {
		if e.Subject == id {
			did[e.Operation+" "+e.Station]++
		}
	}
	if did["engine.started first"] != 1 || did["engine.started second"] != 2 || did["engine.lapsed second"] != 1 {
		t.Errorf("AC4: the record is %v", did)
	}

	back := prime.serve()
	prime.until("the killed one stands by", func() bool { return strings.Contains(back.log.String(), "and this machine stands by") })
	prime.until("and has the record", at(prime, "last"))
	if primeOf(hosts) != next {
		t.Error("AC8: the host that came back is prime")
	}
	next.until("all is sent", func() bool { return next.status().Joined.Unsent == 0 })
	read := first.readBack(b, server)
	if kept := next.kept(); !slices.Equal(read, kept[:len(read)]) || ledger.Verify(read) != nil {
		t.Error("AC3: the hub holds another ledger than the prime")
	}
	if shown := prime.status().Joined.Hosts; len(shown) != 3 {
		t.Errorf("AC6: the hosts are %+v", shown)
	}
}

func TestAMachineThatWasAwayBringsItsFactoryUpToDateAndDoesAStoryAC5(t *testing.T) {
	t.Parallel()
	first := install(t)
	server, b := first.signInService()
	first.makeFactory()
	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, first.home, "clone", "-q", "--bare", first.factory, bare)
	git(t, first.factory, "remote", "add", "origin", bare)
	first.login(server, b)
	first.ok("join")
	at := first.serve()
	first.until("the first is prime", func() bool { return strings.Contains(at.log.String(), "this machine is prime") })
	second := first.another()
	git(t, second.factory, "remote", "set-url", "origin", bare)
	git(t, second.factory, "remote", "set-branches", "origin", "main")
	second.login(server, b, "--device")
	second.ok("join")
	away := second.serve()
	second.until("the second stands by", func() bool { return strings.Contains(away.log.String(), "this machine stands by") })
	second.stop(away)

	stage := t.TempDir()
	git(t, first.factory, "checkout", "-q", "-b", "next")
	writeFile(t, filepath.Join(first.factory, ".satelle", "scripts", "work"),
		"#!/bin/sh\necho \"changed $HOME\" >> "+stage+"/$SATELLE_ITEM\nwhile [ ! -e "+stage+"/open ]; do sleep 0.1; done\n")
	git(t, first.factory, "commit", "-q", "--all", "-m", "Change")
	first.ok("apply")
	git(t, first.factory, "commit", "-q", "--allow-empty", "-m", "Later")
	git(t, first.factory, "push", "-q", "origin", "next")
	first.until("the hub knows of it", func() bool { return first.status().Joined.Unsent == 0 })

	back := second.serve()
	var ids []string
	for n := range 2 {
		file := filepath.Join(first.home, "story.toml")
		writeFile(t, file, fmt.Sprintf("title = \"story %d\"\ntext = \"a text\"\nrepository = \"trial\"\n", n))
		ids = append(ids, first.raise(file))
	}
	first.until("each machine does one", func() bool {
		var by []string
		for _, id := range ids {
			said, _ := os.ReadFile(filepath.Join(stage, id))
			by = append(by, string(said))
		}
		slices.Sort(by)
		want := []string{"changed " + first.home + "\n", "changed " + second.home + "\n"}
		slices.Sort(want)
		return slices.Equal(by, want)
	})
	writeFile(t, filepath.Join(stage, "open"), "")
	first.until("both end", func() bool {
		ended := first.ok("story", "ls")
		return !slices.ContainsFunc(ids, func(id string) bool { return !regexp.MustCompile(id + `\s+small\s+last`).MatchString(ended) })
	})
	if said := back.log.String(); strings.Contains(said, "Not a valid object name") {
		t.Errorf("AC1: the second used the commit before it had it:\n%s", said)
	}
}
