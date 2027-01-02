package integration

import (
	"fmt"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	calm  = "name = \"calm\"\nstart = \"idle\"\n[steps.idle]\n[steps.shelf]\n[steps.over]\nend = true\n[[route]]\nfrom = [\"idle\"]\nto = \"shelf\"\nby = [\"mover\", \"orchestrator\"]\n[[route]]\nfrom = [\"shelf\"]\nto = \"over\"\n"
	steer = "name = \"steer\"\nstart = \"steers\"\n[steps.steers]\nagent = \"coder\"\nskill = \"do\"\nprime = true\norchestrates = true\npass = \"over\"\n[steps.over]\nend = true\n"
)

func TestAPersonAndTheirSessionChangeTheFactoryFromAMachineThatStandsBy(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.serveThePages()
	prime := w.machine("prime", w.newer)
	prime.makeFactory("trial", map[string]string{
		"satelle.toml": strings.Replace(settings("trial", ""), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\", \"mover\"]\n%q = [\"guest\"]\n[roles]\nreader = []\nmover = []\n"+
			"admin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nguest = [\"see\"]\n[session]\ngone_after = \"1h\"\nyields_after = \"1h\"\n[trial]\nends = [\"shelf\"]\n", u.Username), 1),
		"workflows/calm.toml":  calm,
		"workflows/steer.toml": steer,
		"workflows/rules.toml": rules + "[[workflows.rule]]\ncategory = \"steer\"\nworkflow = \"steer\"\n[requests]\nworkflow = \"calm\"\n",
	})
	prime.works()
	w.await("the first machine is prime", func() bool { return prime.status().prime() })
	other := w.machine("other", w.newer)
	other.clones("trial")
	other.works()
	w.await("the second machine stands by", func() bool { s := other.status(); return s.Serving && len(s.Joined.Hosts) == 2 && !s.prime() })
	if out, err := prime.satelle("request", "The user name asks"); err == nil {
		t.Fatalf("the user name of this machine has a right of its own, and the test shows nothing:\n%s", out)
	}

	session := *other
	session.env = append(slices.Clone(other.env), "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=s-1")
	givers := []struct {
		at                  *machine
		name, kind, set, id string
	}{{other, u.Username, "person", "max_stories=1", ""}, {&session, "claude", "agent", "machine_type=balanced", ""}}
	both := func(args ...string) (said []string) {
		t.Helper()
		var runs []*testutil.Program
		for _, g := range givers {
			given := slices.Clone(args)
			for i, a := range given {
				given[i] = strings.NewReplacer("ID", g.id, "KIND", g.kind, "SETTING", g.set).Replace(a)
			}
			runs = append(runs, testutil.Start(t, g.at.command(given...)))
		}
		for _, run := range runs {
			w.endsWell(run)
			said = append(said, strings.TrimSpace(run.Said()))
		}
		return said
	}
	for i, said := range both("request", "The KIND asks") {
		givers[i].id = regexp.MustCompile(`sto_\w+`).FindString(said)
	}
	for i, said := range both("story", "tag", "ID", "--add", "big") {
		if said != givers[i].id {
			t.Errorf("story tag prints %q", said)
		}
	}
	const roleless = ": a session did not get its role"
	w.await("the prime shows that the session did not get its role", func() bool {
		return strings.Contains(prime.ok("status"), roleless) && strings.Contains(w.open("/f/trial/needs"), roleless)
	})
	w.await("the session reads on its machine what it took through the prime", func() bool {
		return strings.Contains(session.ok("brief"), "This session took, and it has not ended: 1\n- "+givers[1].id+" ")
	})
	w.await("the page no longer shows a session without its role", func() bool { return !strings.Contains(w.open("/f/trial/needs"), roleless) })
	both("move", "ID", "shelf", "it is next")
	both("hold", "ID", "wait for the ink")
	both("setting", "SETTING", "said by a KIND")
	number := both("message", "tell", "ID", "Look at it")[0]
	const neither = "a session or an agent that acts as the orchestrator says what it has begun on"
	if out, err := other.satelle("begin", number); err == nil || !strings.Contains(out, neither) {
		t.Errorf("begin of a person ends with %v\n%s", err, out)
	}
	session.ok("begin", number)

	push := func(title, name, text, branch string) string {
		t.Helper()
		writeFile(t, filepath.Join(other.factory, ".satelle", name), text)
		git(t, other.factory, "add", "--all")
		git(t, other.factory, "commit", "-q", "-m", title)
		git(t, other.factory, "push", "-q", "origin", "HEAD:"+branch)
		return git(t, other.factory, "rev-parse", "HEAD")
	}
	git(t, other.factory, "checkout", "-q", "-b", "side")
	tried := push("Try the calm way", "workflows/rules.toml", "[[workflows.rule]]\ncategory = \"tried\"\nworkflow = \"calm\"\n"+rules+"[requests]\nworkflow = \"calm\"\n", "side")
	git(t, other.factory, "checkout", "-q", "main")
	head := push("Do it well", "skills/do.md", "Do it well.\n", "main")
	if held := git(t, prime.factory, "rev-list", "--all"); strings.Contains(held, tried) || strings.Contains(held, head) {
		t.Fatal("the prime has the commits already, and the test shows nothing")
	}
	file := filepath.Join(other.home, "tried.toml")
	writeFile(t, file, "title = \"Try it\"\ntext = \"a text\"\ncategory = \"tried\"\nrepository = \"trial\"\n")
	trial := strings.Fields(other.ok("story", "new", file, "--commit", "side"))[0]
	if said := other.ok("apply"); !strings.Contains(said, "applied "+head) {
		t.Errorf("apply prints %q", said)
	}
	for _, want := range []struct{ did, item, commit string }{{"tried", trial, tried}, {"applied", "", head}} {
		n := 0
		for _, e := range prime.log() {
			if e.Did == want.did && (want.item == "" || e.Item == want.item) && e.Evidence.Set.Source == want.commit && e.Actor == u.Username && e.Kind == "person" && e.Evidence.SignedIn == "ann" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("the prime has %d entries %s of commit %s", n, want.did, want.commit)
		}
	}

	var this string
	for _, h := range other.status().Joined.Hosts {
		if h.This {
			this = fmt.Sprintf("machine %d", h.ID)
		}
	}
	if said := other.ok("lead", this); !strings.HasSuffix(said, "("+this+") is prime") || strings.Contains(said, "\n") {
		t.Errorf("lead prints %q", said)
	}
	w.await("the machine that asked leads, and its log says who moved the role", func() bool {
		return other.status().prime() && slices.ContainsFunc(other.log(), func(e entry) bool {
			return e.Did == "host.led" && e.Actor == u.Username && e.Kind == "person" && e.Evidence.SignedIn == "ann"
		})
	})

	log := prime.log()
	for _, g := range givers {
		acts := map[string]int{"created": 1, "tagged": 1, "moved": 1, "paused": 1, "running.set": 1, "orchestrator.began": 0}
		if g.kind == "agent" {
			acts["orchestrator.began"] = 1
		}
		for did, want := range acts {
			n := 0
			for _, e := range log {
				if e.Did != did || e.Kind != g.kind {
					continue
				}
				n++
				if e.Actor != g.name || e.Evidence.SignedIn != "ann" || strings.HasPrefix(e.Item, "sto_") && e.Item != g.id {
					t.Errorf("%s of a %s is recorded as %+v", did, g.kind, e)
				}
			}
			if n != want {
				t.Errorf("the prime has %d entries %s of a %s", n, did, g.kind)
			}
		}
	}
	for _, g := range givers {
		i := slices.IndexFunc(prime.stories(), func(s story) bool { return s.ID == g.id })
		if i < 0 || !slices.Contains(prime.stories()[i].Tags, "big") {
			t.Errorf("the story of the %s has no tag on the prime", g.kind)
		}
	}
}
