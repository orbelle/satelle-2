package main

import (
	"bytes"
	"fmt"
	"maps"
	"os/user"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (s *cloudStandIn) anotherLeads() {
	token := s.signs("attic", cloud.ByPerson)
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[token]
	h.Does, h.Manages, h.Seen, h.Serves = staff.Lead, true, time.Now().UTC(), true
	s.prime = h.ID
}

func (s *cloudStandIn) sent() []cloud.Command {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.commands)
}

func standsBy(t *testing.T, w *world) *cloudStandIn {
	t.Helper()
	server := newCloud(t)
	server.anotherLeads()
	w.ok("login", server.URL)
	w.ok("join", "--as", "lead", "--no-service")
	return server
}

func (w *world) carrier(does, account string) func(c cloud.Command) cloud.Answer {
	w.t.Helper()
	return func(c cloud.Command) cloud.Answer {
		f, err := host.Open(w.factory)
		if err != nil {
			w.t.Error(err)
			return cloud.Answer{Refused: err.Error()}
		}
		defer f.Close()
		c.ID, c.Host, c.Account = fmt.Sprintf("cmd_%d", time.Now().UnixNano()), 2, account
		a, err := call{commands: commands}.carries(w.t.Context(), f, host.Carried{Command: c, Hosts: []cloud.Host{{ID: 2, Principal: account, Does: does}}})
		if err != nil {
			w.t.Errorf("%s %q has no answer: %v", c.Act, c.Args, err)
		}
		return a
	}
}

type ending struct {
	out, err string
	code     int
}

func (w *world) prints(input string, args ...string) (p ending) {
	w.t.Helper()
	cmd := w.command(args...)
	var out, fault bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(input), &out, &fault
	if err := cmd.Run(); cmd.ProcessState == nil {
		w.t.Fatal(err)
	}
	return ending{out.String(), fault.String(), cmd.ProcessState.ExitCode()}
}

func TestACommandFromAnotherMachinePrintsAndEndsAsOnThePrime(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	changes := []string{"workflows/factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\n\n[depends]", "satelle.toml", "[machine]", "[session]\ngone_after = \"1h\"\n\n[machine]"}
	here, afar, prime := newWorld(t, changes...), newWorld(t, changes...), newWorld(t, changes...)
	for _, w := range []*world{here, afar, prime} {
		w.ownsPress()
	}
	server := standsBy(t, afar)
	server.carries = prime.carrier(staff.Lead, u.Username)
	before := len(afar.entries("", ""))
	for _, w := range []*world{here, afar} {
		w.env = append(w.env, "TZ=Asia/Tokyo")
		w.write(filepath.Join(w.stage, "story.toml"), "title = \"One\"\ntext = \"a text\"\nrepository = \"child\"\n")
		w.write(filepath.Join(w.stage, "wrong.toml"), "title = \"One\"\ntext = \"a text\"\ncolour = \"red\"\n")
		w.write(filepath.Join(w.stage, "revised.toml"), "title = \"Two\"\ntext = \"another text\"\nrepository = \"child\"\n")
		w.write(filepath.Join(w.stage, "action.toml"), "kind = \"decide\"\ntitle = \"Which lamp\"\nreason = \"both cost money\"\n[[options]]\ntitle = \"the red one\"\nfollows = \"it is dear\"\n[[options]]\ntitle = \"the blue one\"\nfollows = \"it is slow\"\nrecommended = true\n")
	}
	raised := map[*world]string{}
	masks := regexp.MustCompile(`\b(sto|tsk|act|exc)_[0-9a-z]+\b|(is open for repository child |is open )until \S+( \S+)?`)
	for _, c := range []struct {
		code  int
		input string
		args  []string
	}{
		{0, "", []string{"story", "new", "STAGE/story.toml"}},
		{1, "", []string{"story", "new", "STAGE/wrong.toml"}},
		{0, "The lamp flickers.\nCan somebody look?", []string{"request"}},
		{0, "", []string{"story", "tag", "ID", "--add", "big"}},
		{0, "", []string{"story", "tag", "ID", "--add", "big"}},
		{0, "", []string{"hold", "ID", "--until", "2099-01-01T15:00", "too", "early"}},
		{1, "", []string{"hold", "ID", "again"}},
		{0, "", []string{"unhold", "ID"}},
		{1, "", []string{"unhold", "ID"}},
		{1, "", []string{"move", "ID", "nowhere", "why"}},
		{0, "", []string{"setting", "max_stories=2", "it", "is", "hot"}},
		{1, "", []string{"setting", "max_stories=none", "why"}},
		{0, "", []string{"story", "revise", "ID", "STAGE/revised.toml"}},
		{0, "", []string{"ask", "ID", "STAGE/action.toml"}},
		{0, "", []string{"message", "tell", "ID", "Look at it"}},
		{0, "", []string{"message", "tell", "--all", "--until", "2099-01-01T15:00", "Bring ink"}},
		{1, "", []string{"message", "tell", "--all", "Bring ink"}},
		{1, "", []string{"message", "tell", "--all", "--until", "2001-01-01T15:00", "Bring ink"}},
		{1, "", []string{"message", "tell", "--role", "smyth", "--until", "2099-01-01T15:00", "Bring ink"}},
		{1, "", []string{"message", "tell", "--machine", "nowhere", "--until", "2099-01-01T15:00", "Bring ink"}},
		{1, "", []string{"message", "tell", "--all", "--role", "lead", "--until", "2099-01-01T15:00", "Bring ink"}},
		{0, "", []string{"message", "take", "mail"}},
		{0, "", []string{"exception", "begin", "child", "--for", "1h", "the press is down"}},
		{1, "", []string{"exception", "begin", "child", "--for", "1h", "again"}},
		{0, "", []string{"exception", "end", "all of it"}},
		{1, "", []string{"exception", "end", "again"}},
		{1, "", []string{"begin", "ID"}},
		{1, "", []string{"order", "sto_none"}},
		{1, "", []string{"start", "nothing"}},
	} {
		gives := func(w *world) ending {
			args := slices.Clone(c.args)
			for i, a := range args {
				args[i] = strings.ReplaceAll(strings.ReplaceAll(a, "ID", raised[w]), "STAGE", w.stage)
			}
			p := w.prints(c.input, args...)
			if raised[w] == "" {
				raised[w] = strings.TrimSpace(p.out)
			}
			p.out, p.err = masks.ReplaceAllString(p.out, "ID"), masks.ReplaceAllString(p.err, "ID")
			return p
		}
		n := len(server.sent())
		want, got := gives(here), gives(afar)
		if got != want || got.code != c.code {
			t.Errorf("%q on the prime ends with %+v, and from another machine with %+v", c.args, want, got)
		}
		if sent := len(server.sent()); sent != n+1 {
			t.Errorf("%q was sent %d times", c.args, sent-n)
		}
	}
	until := regexp.MustCompile(`"Until":"[^"]+"`)
	on, from := append(here.entries(raised[here], ""), here.entries("", engine.OpMessageToMachines)...), append(prime.entries(raised[afar], ""), prime.entries("", engine.OpMessageToMachines)...)
	if len(on) == 0 || len(on) != len(from) {
		t.Fatalf("the ledger has %d entries, and of the same commands from another machine %d", len(on), len(from))
	}
	for i, e := range on {
		if g := from[i]; g.Did != e.Did || g.Actor != e.Actor || g.Kind != e.Kind || until.FindString(string(g.Evidence)) != until.FindString(string(e.Evidence)) {
			t.Errorf("entry %d is %+v %s, and from another machine %+v %s", i, e, e.Evidence, g, g.Evidence)
		}
	}
	if n := len(afar.entries("", "")); n != before {
		t.Errorf("the machine that asked wrote %d entries of its own", n-before)
	}
	for _, args := range [][]string{{"serve"}, {"setting"}, {"begin"}} {
		if a := server.carries(cloud.Command{Act: args[0], Args: args[1:], By: "laptop", Kind: ledger.KindPerson}); !strings.Contains(a.Refused, "does not carry out this command for another machine") {
			t.Errorf("the prime answers %q with %+v", args, a)
		}
	}
	server.carries = func(c cloud.Command) cloud.Answer {
		c.Act = "a later act"
		return prime.carrier(staff.Lead, u.Username)(c)
	}
	const refusal = "hold was not carried out, and nothing was changed: the prime does not carry out this command for another machine: a later act"
	if got := afar.prints("", "hold", raised[afar], "why"); got.code != 1 || got.out != "" || !strings.Contains(got.err, refusal) {
		t.Errorf("a command that the prime does not know ends with %+v", got)
	}
	n := len(server.sent())
	if got := afar.prints("", "story", "tag", raised[afar], "big"); got.code != 2 || !strings.HasPrefix(got.err, "satelle COMMAND") || len(server.sent()) != n {
		t.Errorf("a command that is not written as the list says ends with %d and is sent", got.code)
	}
}

func TestAnApplyAndATrialFromAnotherMachineTakeTheCommitThatIsThere(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	trials := []string{"satelle.toml", "[people]", "[trial]\nends = [\"backlog\"]\n\n[people]"}
	here, afar, prime := newWorld(t, trials...), newWorld(t, trials...), newWorld(t, trials...)
	server := standsBy(t, afar)
	server.carries = prime.carrier(staff.Lead, u.Username)
	origin := filepath.Join(prime.stage, "origin.git")
	prime.git(prime.stage, "init", "--quiet", "--bare", origin)
	for _, w := range []*world{afar, prime} {
		w.git(w.factory, "remote", "add", "origin", origin)
	}
	both := func(title string, change func(w *world)) {
		t.Helper()
		for _, w := range []*world{here, afar} {
			change(w)
			w.commit(w.factory, title)
			w.write(filepath.Join(w.stage, "trial.toml"), "title = \"Try it\"\ntext = \"a text\"\nrepository = \"child\"\n")
		}
	}
	prime.edit("skills/plan.md", "", "Of the prime. ")
	prime.commit(prime.factory, "Only on the prime")
	both("With a note", func(w *world) {
		w.edit("skills/plan.md", "", "Plan. ")
		w.edit("satelle.toml", `["owner", "editor"]`, `["owner"]`)
	})
	apply, try := []string{"apply"}, []string{"story", "new", "trial.toml", "--commit", "HEAD"}
	gives := func(w *world, args []string) ending {
		args = slices.Clone(args)
		if len(args) > 2 {
			args[2] = filepath.Join(w.stage, args[2])
		}
		return w.prints("", args...)
	}

	applied := len(prime.entries("", "applied"))
	for _, args := range [][]string{apply, try} {
		if got := gives(afar, args); got.code != 1 || got.out != "" || !strings.Contains(got.err, "push it first") {
			t.Errorf("%q of a commit that is not pushed ends with %+v", args, got)
		}
	}
	if n := len(prime.entries("", "applied")); n != applied || len(prime.items()) != 0 {
		t.Errorf("a commit that is not pushed left %d entries more and the stories %v", n-applied, prime.items())
	}

	masks := regexp.MustCompile(`\bsto_[0-9a-z]+\b|\b[0-9a-f]{40}\b|\b[0-9a-f]{12}\b`)
	same := func(code int, holds string, args []string) (id string) {
		t.Helper()
		want, got := gives(here, args), gives(afar, args)
		id = strings.TrimSpace(got.out)
		for _, p := range []*ending{&want, &got} {
			p.out, p.err = masks.ReplaceAllString(p.out, "ID"), masks.ReplaceAllString(p.err, "ID")
		}
		if got != want || got.code != code || !strings.Contains(got.out+got.err, holds) {
			t.Errorf("%q on the prime ends with %+v, and from another machine with %+v", args, want, got)
		}
		return id
	}
	pushed := func() string {
		t.Helper()
		afar.git(afar.factory, "push", "--quiet", "--force", "origin", "HEAD:refs/heads/side")
		return afar.head()
	}
	head := pushed()
	id := same(0, "note: ", try)
	if it := prime.items()[id]; it.Title != "Try it" || it.Trial == nil || it.Trial.Commit != head {
		t.Errorf("the trial on the prime is %+v, and HEAD is %s", it, head)
	}
	same(0, "note: ", apply)
	if _, said := prime.lastApplied(); said.Set.Source != head || head == prime.head() {
		t.Errorf("the prime applied %s, and HEAD of the machine that asked is %s", said.Set.Source, head)
	}
	same(0, "is already applied", apply)

	both("It cannot be loaded", func(w *world) { w.edit("workflows/delivery.toml", "start =", "colour = 1\nstart =") })
	pushed()
	same(1, "unknown key colour", apply)
	same(1, "unknown key colour", try)
	if _, said := prime.lastApplied(); said.Set.Source != head {
		t.Errorf("the prime applied %s, which cannot be loaded", said.Set.Source)
	}

	n := len(server.sent())
	if got := gives(afar, []string{"story", "new", "trial.toml", "--commit", "nowhere"}); got.code != 1 || !strings.Contains(got.err, "has no commit nowhere") || len(server.sent()) != n {
		t.Errorf("a name that is not known where it is given ends with %+v", got)
	}
	for _, c := range []cloud.Command{{Act: "apply"}, {Act: "story new", Args: []string{"trial.toml", "--commit", "main"}, Text: []byte("title = \"Try it\"\ntext = \"a text\"\n")}} {
		for _, name := range []string{"", "main"} {
			c.Commit, c.By, c.Kind = name, "laptop", ledger.KindPerson
			if a := server.carries(c); a.Exit == nil || *a.Exit != 1 || !strings.Contains(string(a.Err), "names no commit by its whole ID") {
				t.Errorf("%s with the commit %q is answered with %+v", c.Act, name, a)
			}
		}
	}
}

func TestAMachineSignedInForWorkRefusesACommandAndSendsNothing(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	server.anotherLeads()
	server.carries = func(cloud.Command) cloud.Answer { return cloud.Answer{Exit: new(int)} }
	id := w.story("Part one", "a text")
	server.work = true
	plain := w.env
	w.env = append(slices.Clone(plain), "SATELLE_AGENT_SIGNIN_KEY="+server.newKey(t, "work"))
	w.ok("login", server.URL, "--key")
	w.env = plain
	w.ok("join", "--as", "lead", "--no-service")
	session, before := w.asSession(), len(w.entries("", ""))
	acts := [][]string{{"hold", id, "wait"}, {"request", "The lamp flickers."}, {"setting", "max_stories=2", "it is hot"}}
	for _, args := range acts {
		w.refused("is prime for this factory, so run it there", args...)
		session.refused("is prime for this factory, so run it there", args...)
		for _, given := range []*world{w, session} {
			if p := given.prints("", args...); p.code != 1 {
				t.Errorf("%q ends with %+v", args, p)
			}
		}
	}
	if sent := server.sent(); len(sent) != 0 {
		t.Errorf("a machine for work sent %+v", sent)
	}
	if n := len(w.entries("", "")); n != before {
		t.Errorf("the refused commands wrote %d entries", n-before)
	}
	w.ok("login", server.URL)
	w.ok("join", "--as", "lead", "--no-service")
	for _, args := range acts {
		w.ok(args...)
		session.ok(args...)
	}
	kinds := map[string]int{}
	for _, c := range server.sent() {
		kinds[c.Kind]++
	}
	if kinds[ledger.KindPerson] != len(acts) || kinds[ledger.KindAgent] != len(acts) {
		t.Errorf("once a person has signed in it sent %v", kinds)
	}
}

func TestEachCommandNamesTheStoriesThatAMachineOfAContributorMayChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\n\n[depends]")
	file := []byte("title = \"One\"\ntext = \"a text\"\nrepository = \"child\"\n")
	gives := func(does, account, act string, text []byte, args ...string) string {
		t.Helper()
		a := w.carrier(does, account)(cloud.Command{Act: act, Args: args, Text: text, By: "laptop", Kind: ledger.KindPerson})
		if a.Exit == nil {
			t.Fatalf("%s %q is answered with %+v", act, args, a)
		}
		if *a.Exit == 0 {
			return string(a.Out)
		}
		return string(a.Err)
	}
	theirs := strings.TrimSpace(gives(staff.Own, "bo", "story new", file, "one.toml"))
	other := strings.TrimSpace(gives(staff.Lead, "ann", "story new", file, "one.toml"))
	if !strings.HasPrefix(theirs, "sto_") || !strings.HasPrefix(other, "sto_") {
		t.Fatalf("the stories are %q and %q", theirs, other)
	}
	if said := gives(staff.Own, "bo", "request", nil, "The lamp flickers."); !strings.HasPrefix(said, "sto_") {
		t.Errorf("a request from a machine that does own ends with %q", said)
	}
	const machine = "the machine that asks"
	only := machine + " changes only stories that bo contributes to, and " + other + " is none"
	about := map[string][]string{
		"story revise": {"ID", "one.toml"}, "story tag": {"ID", "--add", "big"}, "story contributor": {"ID", "add", "nobody"},
		"hand-in":      {"ID", "--repository", "child", "--branch", "b", "--commit", "c"},
		"process take": {"ID"}, "process decline": {"ID", "why"}, "move": {"ID", "nowhere", "why"}, "hold": {"ID", "why"}, "unhold": {"ID"},
		"answer": {"ID", "owner", "yes", "why"}, "ask": {"ID", "one.toml"}, "raise": {"blocker", "--story", "ID", "No ink"},
		"explain": {"1", "--story", "ID", "why"}, "message tell": {"ID", "Look"}, "message write": {"ID", "Look"},
		"message receive": {"ID", "--way", "mail", "--id", "1", "--from", "cy", "Look"},
		"machine changed": {"nut", "ID", "why"},
	}
	none := map[string][]string{
		"apply": {},
		"order": {theirs}, "finding settle": {"1", "why"}, "begin": {theirs}, "leave": {theirs}, "reply": {"1", "done"}, "take-back": {"1"}, "seen": {"1"},
		"action pass": {"1", "why"}, "action withdraw": {"1", "why"}, "action resolve": {"1", "why"},
		"message ask": {"north", "Why"}, "message read": {"1"}, "message answer": {"1", "why"}, "message decline": {"1", "--affects", "all", "why"}, "message take": {"mail"}, "message sent": {"1"}, "message delivered": {"1"}, "message failed": {"1", "why"},
		"lead": {"machine 2"}, "start": {"release"}, "setting": {"max_stories=2", "why"}, "schedule start": {"nightly"}, "schedule hold": {"nightly", "why"}, "schedule unhold": {"nightly"},
		"exception begin": {"child", "--for", "1h", "why"}, "exception end": {"all of it"},
	}
	for _, act := range ofPrime {
		if act == "story new" || act == "request" {
			continue
		}
		args, names := about[act]
		if !names {
			if args = none[act]; args == nil {
				t.Errorf("nothing is tried of %s", act)
				continue
			}
			if said := gives(staff.Own, "bo", act, file, args...); !strings.Contains(said, machine+" does own, and "+act+" is not given from there") {
				t.Errorf("%s from a machine that does own ends with %q", act, said)
			}
			if said := gives(staff.Watch, "bo", act, file, args...); !strings.Contains(said, machine+" changes nothing: it does watch") {
				t.Errorf("%s from a machine that does watch ends with %q", act, said)
			}
			continue
		}
		of := func(id string) (given []string) {
			for _, a := range args {
				given = append(given, strings.Replace(a, "ID", id, 1))
			}
			return given
		}
		if said := gives(staff.Own, "bo", act, file, of(other)...); !strings.Contains(said, only) {
			t.Errorf("%s of a story of somebody else ends with %q", act, said)
		}
		if said := gives(staff.Own, "bo", act, file, of(theirs)...); strings.Contains(said, machine) {
			t.Errorf("%s of their own story ends with %q", act, said)
		}
		if said := gives(staff.Watch, "bo", act, file, of(theirs)...); !strings.Contains(said, machine+" changes nothing: it does watch") {
			t.Errorf("%s from a machine that does watch ends with %q", act, said)
		}
	}
	if said := gives(staff.Own, "bo", "story new", file, "one.toml", "--commit", "HEAD"); !strings.Contains(said, machine+" does own, and trial is not given from there") {
		t.Errorf("a trial from a machine that does own ends with %q", said)
	}
	toAll := []string{"--all", "--until", "2099-01-01T15:00", "Look"}
	if said := gives(staff.Own, "bo", "message tell", nil, toAll...); !strings.Contains(said, machine+" does own, and message tell is not given from there") {
		t.Errorf("a message to all machines from one that does own ends with %q", said)
	}
	if said := gives(staff.Watch, "bo", "message tell", nil, toAll...); !strings.Contains(said, machine+" changes nothing: it does watch") {
		t.Errorf("a message to all machines from one that does watch ends with %q", said)
	}
	for act, args := range map[string][]string{"story tag": {theirs, other, "--add", "more"}, "hold": {theirs, "--after", other, "why"}} {
		if said := gives(staff.Own, "bo", act, nil, args...); !strings.Contains(said, only) {
			t.Errorf("%s that names a story of somebody else beside their own ends with %q", act, said)
		}
	}
	for _, act := range []string{"story new", "request"} {
		if said := gives(staff.Watch, "bo", act, file, "one.toml"); !strings.Contains(said, machine+" changes nothing: it does watch") {
			t.Errorf("%s from a machine that does watch ends with %q", act, said)
		}
	}
}

func (s *cloudStandIn) asks(does string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[s.signs("the one that does "+does, cloud.ByPerson)]
	h.Does, h.Seen = does, time.Now().UTC()
	return h.ID
}

func (s *cloudStandIn) carriesOut(factory string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.led(factory).commands
}

func (s *cloudStandIn) hands(w *world, factory string, commands []cloud.Command) (answers map[string]cloud.Answer) {
	w.t.Helper()
	s.mu.Lock()
	s.led(factory).handed = commands
	s.mu.Unlock()
	w.until("the lead of "+factory+" answers each command", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		answers = maps.Clone(s.led(factory).answers)
		return len(answers) == len(commands)
	})
	return answers
}

func TestTheServiceRefusesTheCommandsOfOtherMachinesThatServeRefuses(t *testing.T) {
	t.Parallel()
	joined := func(names ...string) (all []*world, server *cloudStandIn) {
		t.Helper()
		w, server := newWorld(t), newCloud(t)
		w.ok("login", server.URL)
		for _, name := range names {
			f := w.small(name, oneCommand, "machines.toml", "max_stories = 2\n")
			f.ok("apply")
			f.ok("join", "--as", "lead", "--no-service")
			all = append(all, f)
		}
		return all, server
	}
	byHand, ofServe := joined("one")
	byHand[0].serve()
	t.Cleanup(byHand[0].stop)
	given, ofService := joined("one", "two")
	given[0].install()
	given[1].ok("service", "add")
	given[0].boot()
	for _, lead := range []struct {
		server  *cloudStandIn
		factory *world
	}{{ofServe, byHand[0]}, {ofService, given[0]}, {ofService, given[1]}} {
		name := filepath.Base(lead.factory.factory)
		lead.factory.until("the lead of "+name+" tells the server that it carries out commands", func() bool { return lead.server.carriesOut(name) })
	}

	cases := []struct {
		does, kind, act string
		args            []string
		code            int
		says            string
	}{
		{staff.Own, ledger.KindPerson, "setting", []string{"max_stories=2", "why"}, 1, "does own, and setting is not given from there"},
		{staff.Watch, ledger.KindPerson, "hold", []string{"sto_none", "why"}, 1, "changes nothing: it does watch"},
		{staff.Lead, ledger.KindPerson, "apply", nil, 1, "names no commit by its whole ID"},
		{staff.Lead, ledger.KindPerson, "serve", nil, -1, "does not carry out this command for another machine"},
		{staff.Lead, ledger.KindSatelle, "setting", []string{"max_stories=2", "why"}, 1, "only a person or their agent session gives a command from another machine"},
		{staff.Lead, ledger.KindPerson, "order", []string{"sto_none"}, 1, "sto_none"},
		{staff.Lead, ledger.KindPerson, "setting", []string{"max_stories=2", "why"}, 0, ""},
	}
	answered := func(w *world, server *cloudStandIn) map[string]cloud.Answer {
		t.Helper()
		asks := map[string]int64{}
		for _, does := range []string{staff.Own, staff.Watch, staff.Lead} {
			asks[does] = server.asks(does)
		}
		var commands []cloud.Command
		for i, c := range cases {
			commands = append(commands, cloud.Command{ID: fmt.Sprintf("cmd_%d", i), Act: c.act, Args: c.args, By: "laptop", Kind: c.kind, Host: asks[c.does], Account: "ann"})
		}
		return server.hands(w, "one", commands)
	}
	want, got := answered(byHand[0], ofServe), answered(given[0], ofService)
	for i, c := range cases {
		id := fmt.Sprintf("cmd_%d", i)
		a, b := want[id], got[id]
		if !reflect.DeepEqual(a, b) {
			t.Errorf("serve answers %s %q with %q %q %q, and the service with %q %q %q", c.act, c.args, a.Out, a.Err, a.Refused, b.Out, b.Err, b.Refused)
		}
		code := -1
		if b.Exit != nil {
			code = *b.Exit
		}
		if code != c.code || !strings.Contains(string(b.Err)+b.Refused, c.says) {
			t.Errorf("the service answers %s %q of a machine that does %s with %d %q %q", c.act, c.args, c.does, code, b.Err, b.Refused)
		}
	}
	for _, f := range []struct {
		w    *world
		sets int
	}{{byHand[0], 1}, {given[0], 1}, {given[1], 0}} {
		if n := len(f.w.entries("", "running.set")); n != f.sets {
			t.Errorf("%s has %d entries of a setting, and not %d", f.w.factory, n, f.sets)
		}
	}
}

func TestAnInterruptedCommandIsWithdrawnAndSaysSo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", "a text")
	server := standsBy(t, w)
	hold := testutil.Start(t, w.command("hold", id, "wait"))
	w.until("the command waits for the prime", func() bool { return len(server.sent()) == 1 })
	w.must(hold.Cmd.Process.Signal(syscall.SIGINT))
	w.until("the command ends", hold.Ended)
	w.tells(hold.Said(), "hold: it was stopped before the prime had answered; it was withdrawn before the prime had it, and is never carried out")
	if code := hold.Cmd.ProcessState.ExitCode(); code != 1 {
		t.Errorf("it ends with %d", code)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if !slices.Equal(server.back, []string{server.commands[0].ID}) {
		t.Errorf("of %+v it withdrew %q", server.commands, server.back)
	}
}
