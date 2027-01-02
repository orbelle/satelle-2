package integration

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (m *machine) startsFromTheSmallOne() {
	t := m.w.t
	t.Helper()
	m.factory = filepath.Join(m.home, "trial")
	git(t, m.home, "init", "-q", "-b", "main", m.factory)
	remote := filepath.Join(m.w.remotes, "trial.git")
	git(t, m.home, "init", "-q", "--bare", "-b", "main", remote)
	git(t, m.factory, "remote", "add", "origin", remote)
	const lacks = `schedule upkeep: repository is "fill-in"`
	if said := m.ok("init", "--from", filepath.Join(shelf, "source"), "--folder", "starter"); !strings.Contains(said, lacks) {
		t.Errorf("init does not name what is to be filled in:\n%s", said)
	}
	fills := func(file, from, to string) {
		t.Helper()
		at := filepath.Join(m.factory, ".satelle", file)
		text := readIf(t, at)
		if !strings.Contains(text, from) {
			t.Fatalf("%s does not hold %q:\n%s", file, from, text)
		}
		writeFile(t, at, strings.ReplaceAll(text, from, to))
	}
	fills("satelle.toml", " = []\n", " = [\"owner\"]\n\n[apply]\nworkflow = \"substrate\"\nby = [\"owner\"]\n\n[session]\nskill = \"session\"\n")
	const unfilled, purpose = "FILL IN: what this factory makes, for whom, and what matters most in it.", "This factory writes letters to its readers."
	fills("skills/session.md", unfilled, purpose)
	fills("workflows/factory.toml", "fill-in", "trial")
	fills("skills/request.md", "fill-in", "trial")
	writeFile(t, filepath.Join(m.factory, ".satelle", "scripts", "test"), "#!/bin/sh\ntest -s letter\n")
	git(t, m.factory, "add", "--all")
	git(t, m.factory, "commit", "-q", "-m", "Start")
	git(t, m.factory, "push", "-q", "origin", "main")
	m.ok("check")
	m.inPerson("apply --first 'a new factory'")
	session := *m
	session.env = append(slices.Clone(m.env), "CLAUDECODE=1")
	words := strings.TrimSpace(readIf(t, filepath.Join(m.factory, ".satelle", "skills", "session.md")))
	if said := session.ok("brief"); !strings.Contains(said, words) || !strings.Contains(words, purpose) {
		t.Errorf("once applied the brief of a session does not say what the factory is for:\n%s", said)
	}
}

func (m *machine) asksForALetter() (request string) {
	m.w.t.Helper()
	return strings.Fields(m.ok("request", "A letter for the reader, please.\n"+
		`gives-read "stories":[{"title":"A letter","text":"Dear reader\nmake letter kind | kinder","repository":"trial"}]`))[0]
}

func (m *machine) endsWithItsStory(request, workflow string) (id string) {
	w := m.w
	w.t.Helper()
	w.await("the request becomes a story, and both end", func() bool {
		for _, s := range m.stories() {
			if s.ID != request && s.Workflow == workflow {
				id = s.ID
			}
		}
		return id != "" && m.ended(request, id)
	})
	log := m.log()
	for item, end := range map[string]string{request: "closed", id: "done"} {
		if !slices.ContainsFunc(log, func(e entry) bool { return e.Item == item && e.Did == "moved" && e.Evidence.To == end }) {
			w.t.Errorf("%s did not come to %s:\n%s", item, end, m.ok("log"))
		}
	}
	return id
}

func (m *machine) sendsTheLetter(request string) (id string) {
	w := m.w
	w.t.Helper()
	id = m.endsWithItsStory(request, "delivery")
	if letter := git(w.t, filepath.Join(w.remotes, "trial.git"), "show", "main:letter"); strings.TrimSpace(letter) != "kind" {
		w.t.Errorf("the letter on the branch says %q", letter)
	}
	return id
}

func (m *machine) startedWithGatesByName(id string) (did []string) {
	m.w.t.Helper()
	did = m.doers(id)
	if len(did) > 2 {
		slices.Sort(did[1:3])
	}
	return did
}

func TestAFactoryStartedFromTheSmallOneLandsWhatIsAskedOnlyTestedAndReviewedByAnotherAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	m := w.machine("laptop", w.newer)
	m.startsFromTheSmallOne()
	m.serve()
	steps := func(id string, want ...string) {
		t.Helper()
		did := m.startedWithGatesByName(id)
		for i, work := range did {
			did[i], _, _ = strings.Cut(work, " on ")
		}
		if !slices.Equal(did, want) {
			t.Errorf("of %s these were started: %q, and not %q", id, did, want)
		}
	}
	steps(m.sendsTheLetter(m.asksForALetter()), "code", "code review", "code test")

	const agents = ".satelle/agents.toml"
	same := strings.Replace(readIf(t, filepath.Join(m.factory, agents)), `family = "gemini"`, `family = "claude"`, 1)
	writeFile(t, filepath.Join(w.stage, "same"), same)
	request := strings.Fields(m.ok("request", "Both agents are to be of one family.\n"+
		`gives-read "stories":[{"title":"One family","text":"For the owner\ncopy `+agents+` same","repository":"trial","category":"substrate"}]`))[0]
	steps(m.endsWithItsStory(request, "substrate"), "propose", "propose review", "propose validate", "land", "apply")

	id := m.raise("A second letter", "Dear reader\nmake second kind | kinder")
	var came entry
	w.await("the second letter is approved or blocked", func() bool {
		log := m.log()
		at := slices.IndexFunc(log, func(e entry) bool {
			return e.Item == id && e.Did == "moved" && (e.Evidence.To == "approved" || e.Evidence.To == "blocked")
		})
		if at >= 0 {
			came = log[at]
		}
		return at >= 0
	})
	if came.Evidence.To != "blocked" || !strings.Contains(came.Evidence.Reason, "asks for another model family than claude") {
		t.Errorf("a change that its own family reviewed came to %s: %s", came.Evidence.To, came.Evidence.Reason)
	}
}

func TestALeadAndAWorkerOfAFactoryStartedFromTheSmallOneTakeARequestToItsEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	person := w.machine("laptop", w.newer)
	person.startsFromTheSmallOne()
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	key := person.keyOf("trial", "containers", "--work")
	lead := w.container("lead", key, "SATELLE_CAN_RUN=lead")
	w.await("the container with the role lead leads", func() bool { return lead.status().prime() })
	worker := w.container("worker", key, "SATELLE_CAN_RUN=worker", "SATELLE_MACHINE_TYPE=server")

	request := person.asksForALetter()
	id := lead.sendsTheLetter(request)
	if did, want := lead.doers(request), []string{"read on " + lead.worker()}; !slices.Equal(did, want) {
		t.Errorf("of the request these were started: %q, and not %q", did, want)
	}
	on := " on " + worker.worker()
	if did, want := lead.startedWithGatesByName(id), []string{"code" + on, "code review" + on, "code test" + on}; !slices.Equal(did, want) {
		t.Errorf("of the story these were started: %q, and not %q", did, want)
	}
	var released []string
	for _, e := range lead.log() {
		if e.Did == "started" && e.Item != id && e.Item != request {
			released = append(released, strings.TrimSpace(e.Step+" "+e.Evidence.Gate)+" on "+e.Evidence.Worker)
		}
	}
	if want := []string{"merge" + on, "merge test" + on, "land" + on}; !slices.Equal(released, want) {
		t.Errorf("of its release these were started: %q, and not %q", released, want)
	}
}
