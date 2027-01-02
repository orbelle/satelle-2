package integration

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAPersonSignsInJoinsRaisesAStoryAndSeesItReleasedOnTheWeb(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"workflows/asked.toml": "name = \"asked\"\nstart = \"draft\"\nstuck = \"aside\"\n[steps.draft]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"neat\", \"liked\"]\npass = \"bag\"\n" +
			"[steps.bag]\nqueue = \"post\"\npass = \"sent\"\n[steps.sent]\nend = true\n[steps.aside]\npark = true\n[[route]]\nfrom = [\"aside\"]\nto = \"@prior\"\n[queues.post]\nworkflow = \"round\"\nstart = \"person\"\nmin = 1\n",
		"workflows/round.toml": "name = \"round\"\nstart = \"walk\"\n[steps.walk]\ncommand = \"look\"\npass = \"home\"\n[steps.home]\nend = true\ncarried = \"pass\"\n",
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[depends]\ntag = \"after\"\nmet_by = [\"sent\", \"home\"]\n[workflows]\nfaults = [\"bug\"]\nhelp = [\"aside\"]\n[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n[[workflows.rule]]", 1),
	})
	m.works()
	w.await("this machine is prime, although nobody asked for it", func() bool { return m.status().prime() })

	id := m.raise("A letter", "Dear reader\nmake letter kind | kinder", `category = "letter"`)
	presses := func(view, button string, values url.Values) {
		t.Helper()
		form := regexp.MustCompile(`(?s)<form class="(?:filters|reply)" method="post" action="([^"]+)">(?:[^<]|<[^/]|</[^f])*?>` + button + `</button>`)
		var page *browsertest.Page
		var action []string
		w.await("the page offers "+button, func() bool {
			page = w.browser.Follow(w.browser.Open(w.server + "/f/trial/" + view))
			action = form.FindStringSubmatch(page.Body)
			return action != nil
		})
		w.carriedOut(w.browser.Submit(page, action[1], values))
	}
	field := regexp.MustCompile(`(?s)<form class="reply message" method="post" action="([^"]+)">`)
	var opened *browsertest.Page
	var tell []string
	w.await("the page offers a message to the orchestrator", func() bool {
		opened = w.browser.Open(w.server + "/f/trial/stories/" + id)
		tell = field.FindStringSubmatch(opened.Body)
		return tell != nil
	})
	sent := w.browser.Submit(opened, tell[1], url.Values{"reason": {"Hold it, the stamps are gone"}})
	if stands := shown(w.browser.Follow(sent).Body); !strings.Contains(stands, "Hold it, the stamps are gone waits for the orchestrator") {
		t.Errorf("after it was sent the message does not stand on the page:\n%s", stands)
	}
	w.await("the letter is under Actions with its message", func() bool {
		return strings.Contains(shown(w.item("/f/trial/needs?open="+id).Body), "Message a message waits for the orchestrator")
	})
	var asked struct{ Wishes []struct{ ID uint64 } }
	m.reads(&asked, "status")
	if len(asked.Wishes) != 1 {
		t.Fatalf("satelle status lists the messages %+v", asked.Wishes)
	}
	message := fmt.Sprint(asked.Wishes[0].ID)
	m.ok("hold", id, "--for", message, "the stamps are gone")
	m.ok("message", "answer", message, "It is on hold until there are stamps")
	w.await("the page shows the answer below the message", func() bool {
		return regexp.MustCompile(`Hold it, the stamps are gone \S+ answered, \S+ \S+ UTC It is on hold until there are stamps`).MatchString(shown(w.open("/f/trial/stories/" + id)))
	})
	if page := w.open("/f/trial/stories/" + id); !strings.Contains(page, "on hold until it is taken off: the stamps are gone") {
		t.Errorf("the page does not say what ends the hold:\n%s", page)
	}
	if held := w.browser.Follow(w.browser.Open(w.server + "/f/trial/hold")); held.URL.Path != "/f/trial/stories" || !regexp.MustCompile(`aria-current="page">On hold <span class="count">1<`).MatchString(held.Body) || !strings.Contains(held.Body, ">A letter</a>") {
		t.Errorf("the older address of what is on hold leads to %s, which shows:\n%s", held.URL, shown(held.Body))
	}
	under := func(show string) string {
		return shown(regexp.MustCompile(`(?s)<div class="under">.*?</td>`).FindString(w.open("/f/trial/stories?ended=1&show=" + url.QueryEscape(show) + "&q=letter")))
	}
	if said := under("hold"); !strings.Contains(said, " on hold") || strings.Contains(said, " for ") {
		t.Errorf("while it is held the row of the letter says %q under its title", said)
	}
	m.ok("unhold", id)
	w.await("the row of the letter names the operator", func() bool { return strings.Contains(under("needs"), " operator") })
	presses("needs?open="+id, "Yes", url.Values{"answer": {"yes"}})
	presses("queues/post", "Start post", nil)
	w.await("the page shows the letter as sent", func() bool { return w.pageShows(id, "sent") })
	letter := w.browser.Open(w.server + "/f/trial/stories/" + id)
	if said := shown(letter.Body); !regexp.MustCompile(`Way Step When draft \S+ \S+ UTC bag \S+ \S+ UTC sent \S+ \S+ UTC Gates`).MatchString(said) {
		t.Errorf("the page does not tell the way of the letter:\n%s", said)
	}
	if said := under(""); !strings.HasPrefix(said, "sent") || strings.Contains(said, " for ") {
		t.Errorf("at its end the row of the letter says %q under its title", said)
	}
	if said := shown(letter.Body); !strings.Contains(said, "Compliance complied: it passed every step and check of its workflow") {
		t.Errorf("the page does not say that the letter complied:\n%s", said)
	}
	if stories := w.browser.Click(letter, "category:letter"); stories.URL.Path != "/f/trial/stories" || !strings.Contains(stories.Body, ">A letter</a>") {
		t.Errorf("the category of the letter leads to %s, which shows:\n%s", stories.URL, shown(stories.Body))
	}
	var list *browsertest.Page
	w.await("the tile of the factory counts the letter as done", func() bool {
		list = w.browser.Open(w.server + "/f/")
		return strings.Contains(shown(list.Body), "1 done in 24 hours, 1 machine")
	})
	if page := w.browser.Click(list, "trial"); page.URL.Path != "/f/trial/" || page.Status != http.StatusOK {
		t.Errorf("the tile leads to %s, which answers %d", page.URL, page.Status)
	}

	w.await("satelle story ls shows the letter and its release as ended", func() bool { return m.ended(id) })
	all := m.stories()
	at := slices.IndexFunc(all, func(s story) bool { return s.Workflow == "round" })
	if at < 0 || !all[at].Ended {
		t.Fatalf("satelle story ls shows no release that ended: %+v", all)
	}
	if !w.pageShows(all[at].ID, "home") {
		t.Error("the page does not show the release as ended")
	}
	log := m.log()
	raised := slices.IndexFunc(log, func(e entry) bool { return e.Item == id && e.Did == "created" })
	if raised < 0 {
		t.Fatalf("satelle log does not say who raised the letter: %+v", log)
	}
	terminal := log[raised].Actor
	for _, want := range []struct{ actor, did, reason string }{{"ann", "message.told", ""}, {terminal, "paused", "the stamps are gone"}, {terminal, "message.answered", ""}, {terminal, "unpaused", ""}} {
		if !slices.ContainsFunc(log, func(e entry) bool {
			return e.Actor == want.actor && e.Item == id && e.Did == want.did && e.Evidence.Reason == want.reason
		}) {
			t.Errorf("satelle log does not say that %s did %s to the letter with the reason %q: %+v", want.actor, want.did, want.reason, log)
		}
	}
	if !slices.ContainsFunc(log, func(e entry) bool {
		return e.Actor == "ann" && e.Item == id && e.Did == "finished" && e.Evidence.Gate == "liked"
	}) || !slices.ContainsFunc(log, func(e entry) bool { return e.Actor == "ann" && e.Item == all[at].ID && e.Did == "created" }) {
		t.Errorf("satelle log does not say what ann answered and started: %+v", log)
	}

	page := w.browser.Click(w.browser.Open(w.server+"/f/trial/"), "Performance 1")
	if said := shown(page.Body); !strings.Contains(said, "This page is experimental.") || !regexp.MustCompile(` trial \d+s 1 0% none 1 0 0 0 100% 100% none `).MatchString(said) {
		t.Errorf("the page Performance does not show one story and one run of the queue for trial:\n%s", said)
	}
}

func TestAnOperatorChangesHowMuchAMachineTakesAtATerminalAndReadsItOnTheWeb(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{"machines.toml": ""})
	m.works()
	name, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w.await("this machine is prime", func() bool { return m.status().prime() })
	row := m.shownAs()
	at := "/f/trial/machines?open=" + row
	under := func() string {
		return shown(regexp.MustCompile(`(?s)<div class="under">.*?</td>`).FindString(w.open("/f/trial/machines")))
	}
	most := func() string {
		_, after, _ := strings.Cut(under(), "max :")
		number, _, _ := strings.Cut(after, " ")
		return number
	}
	made := strings.Replace(row, "machine-", "m", 1)
	line := shown(regexp.MustCompile(`(?s)<tr class="row" id="` + row + `">.*?</tr>`).FindString(w.open("/f/trial/machines")))
	if !strings.HasPrefix(line, made+" ") || strings.Count(line+" ", made+" ") != 1 {
		t.Errorf("the row of the machine says %q, and does not begin with %q and have it once", line, made)
	}
	if said := shown(w.item(at).Body); !strings.Contains(said, name) {
		t.Errorf("the opened machine does not say its full name %s:\n%s", name, said)
	}
	set := func() string { return m.ok("setting", "--machine", name) }

	reads := func(what string, want ...string) {
		t.Helper()
		w.await("the opened machine shows "+what, func() bool {
			said := shown(w.item(at).Body)
			return !slices.ContainsFunc(want, func(text string) bool { return !strings.Contains(said, text) })
		})
	}

	w.await("the values of the files are taken over", func() bool { return most() == "dynamic" })
	m.ok("setting", "max_stories=7", "--machine", name, "it has room")
	reads("the number that was set", "Max stories 7 of this machine, set by "+u.Username+" at", "it has room machines.toml says nothing, and the usual value is dynamic")
	if said := set(); !regexp.MustCompile(`(?m)max_stories .*7 +by `+regexp.QuoteMeta(u.Username)+` at .*: it has room`).MatchString(said) || most() != "7" {
		t.Errorf("the line of the machine says %q, and satelle setting:\n%s", most(), said)
	}

	m.ok("setting", "max_stories=-1", "--machine", made, "the load knows better")
	w.await("the page shows that the load decides", func() bool { return most() == "dynamic" })
	m.ok("setting", "max_stories=5", "--machine", name, "I work at it")
	w.await("the page shows what was changed at the terminal", func() bool { return most() == "5" })
	reads("why it was changed", "I work at it")

	m.ok("setting", "machine_type=server", "--machine", name, "it only does stories")
	reads("the type that was set", "Machine type server of this machine, set by "+u.Username+" at", "it only does stories machines.toml says nothing, and the usual value is balanced")
	if said := under(); !strings.Contains(said, "type :server") {
		t.Errorf("after its type was changed the line of the machine says %q", said)
	}
	if said := set(); !regexp.MustCompile(`(?m)machine_type .*server +by ` + regexp.QuoteMeta(u.Username) + ` at .*: it only does stories`).MatchString(said) {
		t.Errorf("satelle setting says of the type:\n%s", said)
	}
	if said := m.ok("status"); !strings.Contains(said, "\nmachine_type server\n") {
		t.Errorf("satelle status says of the type:\n%s", said)
	}

	m.ok("setting", "max_stories=", "--machine", name, "I am away")
	reads("that the number was taken back", "Max stories dynamic the usual value")
	if said := set(); strings.Contains(said, "I work at it") || most() != "dynamic" {
		t.Errorf("after it was taken back the line says %q, and satelle setting:\n%s", most(), said)
	}
}

func TestAnOperatorDecidesOnTheWebAndTheStoryGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"scripts/add":         asksWhichInk,
		"scripts/choice.toml": whichInk,
	})
	m.works()
	id := m.raise("A letter", "Dear reader\nmake letter kind | kinder")
	form := regexp.MustCompile(`(?s)<form class="reply" method="post" action="([^"]+)">.*?>Choose</button>`)
	var page *browsertest.Page
	var action []string
	w.await("the page asks for the decision", func() bool {
		page = w.item("/f/trial/needs?open=" + id)
		action = form.FindStringSubmatch(page.Body)
		return action != nil && strings.HasPrefix(page.URL.Path, "/f/trial/needs/")
	})
	if said := shown(page.Body); !regexp.MustCompile(`Which ink who ?: ?operator kind ?: ?decide story ?: ?` + id + ` waiting ?: ?.*Both cost money.*Black It is dear Blue recommended It fades.*Reason Needed for None of these and Send back Choose None of these Send back Open the story that waits: A letter`).MatchString(said) {
		t.Errorf("the page shows the decision as:\n%s", said)
	}
	if said := m.ok("status"); !regexp.MustCompile(`(?m)^  ` + id + ` +\S+ +operator +A letter `).MatchString(said) {
		t.Errorf("satelle status does not say operator, as the page does:\n%s", said)
	}
	m.ok("hold", id, "--until", "2090-01-01T10:00", "let me think")
	answer := w.browser.Submit(page, action[1], url.Values{"option": {"2"}, "reason": {"it is cheap"}})
	w.carriedOut(answer)
	now := w.browser.Open(w.server + "/f/trial/now")
	if said := shown(now.Body); strings.Contains(said, "answer action") || !strings.Contains(said, "Actions 0 Inbox") {
		t.Errorf("after the answer Active says:\n%s", said)
	}
	row := regexp.MustCompile(`<tr class="row" id="(act_[0-9a-f]+)">`).FindStringSubmatch(w.open("/f/trial/needs"))
	if row == nil {
		t.Fatalf("Actions does not list the answer:\n%s", shown(w.open("/f/trial/needs")))
	}
	opened := w.item("/f/trial/needs?open=" + row[1])
	back := regexp.MustCompile(`<form method="post" action="([^"]+/back)">`).FindStringSubmatch(opened.Body)
	if back == nil || !strings.Contains(shown(opened.Body), "Which ink: 2: Blue") {
		t.Fatalf("Actions does not offer to take the answer back:\n%s", shown(opened.Body))
	}
	now = w.browser.Follow(w.browser.Submit(opened, back[1], nil))
	if !strings.HasSuffix(now.URL.Path, "/now") {
		t.Errorf("taking it back leads to %s", now.URL)
	}
	w.await("the page of the answer says that it was taken back", func() bool {
		return strings.Contains(shown(w.browser.Open(answer.URL.String()).Body), "was taken back")
	})
	m.ok("unhold", id)
	w.await("the page asks for the decision again", func() bool {
		page = w.item("/f/trial/needs?open=" + id)
		action = form.FindStringSubmatch(page.Body)
		return action != nil
	})
	sent := w.browser.Submit(page, action[1], url.Values{"option": {"1"}, "reason": {"it lasts"}})
	if body := w.open("/f/trial/needs"); strings.Contains(body, `id="s-`+id+`"`) {
		t.Errorf("the first page after the answer still lists the decision:\n%s", shown(body))
	}
	w.await("after the answer the tile of the factory has no action", func() bool { return strings.Contains(shown(w.open("/f/")), "Actions 0") })
	done := w.carriedOut(sent)
	if !strings.Contains(shown(done.Body), "Which ink: 1: Black") {
		t.Errorf("the page does not say what was chosen:\n%s", shown(done.Body))
	}
	if body := w.open("/f/trial/needs"); strings.Contains(body, `id="s-`+id+`"`) {
		t.Errorf("the decision is still in the list:\n%s", shown(body))
	}
	w.await("the page shows the story at its end", func() bool { return w.pageShows(id, "last") })
	if said := m.ok("log", id); !regexp.MustCompile(`ann .*replied \d+ 1`).MatchString(said) || !strings.Contains(said, "it lasts") {
		t.Errorf("satelle log does not say what was decided:\n%s", said)
	}
	if said := shown(w.open("/f/trial/stories/" + id)); !regexp.MustCompile(`answered action \d+, Which ink: 1: Black it lasts.* took back answer \d+ to action \d+, Which ink: 2: Blue.* answered action \d+, Which ink: 2: Blue it is cheap.* asked action \d+: Which ink`).MatchString(said) {
		t.Errorf("the history of the story says:\n%s", said)
	}
}

func TestAStoryParkedForAPersonIsAnsweredOnTheWebAndGoesOnWithTheAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"workflows/voyage.toml": "name = \"voyage\"\nstart = \"quay\"\nstuck = \"asked\"\n[steps.quay]\n[steps.asked]\npark = true\nfor = \"person\"\n" +
			"[[steps.asked.answers]]\ntitle = \"Sail\"\nfollows = \"The ship leaves today.\"\nto = \"sea\"\n[[steps.asked.answers]]\ntitle = \"Scuttle\"\nfollows = \"The ship is given up.\"\nto = \"sunk\"\n" +
			"[steps.dock]\npark = true\n[steps.sea]\ncommand = \"sail\"\npass = \"home\"\n[steps.home]\nend = true\n[steps.sunk]\nend = true\n" +
			"[[route]]\nfrom = [\"quay\"]\nto = \"asked\"\n[[route]]\nfrom = [\"asked\"]\nto = \"sea\"\n[[route]]\nfrom = [\"asked\"]\nto = \"sunk\"\n" +
			"[[route]]\nfrom = [\"quay\"]\nto = \"dock\"\n[[route]]\nfrom = [\"dock\"]\nto = \"sea\"\nby = [\"reader\"]\n",
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\nworkflow = \"voyage\"\ncategory = \"voyage\"\n[[workflows.rule]]", 1),
		"scripts/sail":         "#!/bin/sh\nset -eu\n{ grep -m 1 '^title' \"$SATELLE_ASKED\"; echo \"answer $SATELLE_REPLY: $SATELLE_REPLY_NOTE\"; } > logbook\ngit add logbook\ngit commit -q -m \"$(cat logbook)\"\n",
	})
	m.works()
	id := m.raise("The brig", "She is laden", `category = "voyage"`)
	m.ok("move", id, "asked", "Shall the brig leave?")
	form := regexp.MustCompile(`(?s)<form class="reply" method="post" action="([^"]+)">.*?value="1"[^>]*>Sail</button>.*?>Scuttle</button>`)
	var page *browsertest.Page
	var action []string
	w.await("the page asks whether the brig leaves", func() bool {
		page = w.item("/f/trial/needs?open=" + id)
		action = form.FindStringSubmatch(page.Body)
		return action != nil && strings.HasPrefix(page.URL.Path, "/f/trial/needs/")
	})
	if said := shown(page.Body); !regexp.MustCompile(`Shall the brig leave\? who.*Sail The ship leaves today\. Scuttle The ship is given up\. .*Open the story that waits: The brig`).MatchString(said) {
		t.Errorf("the page shows the question as:\n%s", said)
	}
	w.carriedOut(w.browser.Submit(page, action[1], url.Values{"answer": {"1"}, "reason": {"mind the reef"}}))
	w.await("the page shows the story at its end", func() bool { return w.pageShows(id, "home") })
	if said := m.ok("log", id); !regexp.MustCompile(`ann .*moved to sea .*answered "Shall the brig leave\?" with Sail: mind the reef`).MatchString(said) {
		t.Errorf("satelle log does not say who answered what:\n%s", said)
	}
	if said := shown(w.open("/f/trial/stories/" + id)); !regexp.MustCompile(`answered action \d+, Shall the brig leave\?: 1: Sail, which moved it to sea mind the reef`).MatchString(said) {
		t.Errorf("the history of the story says:\n%s", said)
	}
	if said := git(t, m.factory, "log", "--all", "--format=%B"); !regexp.MustCompile(`title = .Shall the brig leave\?.\s+answer 1: mind the reef`).MatchString(said) {
		t.Errorf("the script at sea was not given the question and its answer:\n%s", said)
	}

	id = m.raise("The barge", "She lies at the dock", `category = "voyage"`)
	m.ok("move", id, "dock", "She waits for her papers.")
	file := filepath.Join(m.home, "papers.toml")
	writeFile(t, file, "kind = \"do\"\ntitle = \"Sign her papers\"\nreason = \"Only a person can sign.\"\nsteps = [\"Sign them\"]\n[[moves]]\nanswer = \"done\"\nto = \"sea\"\n")
	number := strings.TrimSpace(m.ok("ask", id, file))
	form = regexp.MustCompile(`(?s)<form class="reply" method="post" action="([^"]+)">.*?value="done"[^>]*>Done</button>`)
	w.await("the page asks for the papers", func() bool {
		page = w.item("/f/trial/needs?open=" + id)
		action = form.FindStringSubmatch(page.Body)
		return action != nil
	})
	if said := shown(page.Body); !strings.Contains(said, "Done It moves "+id+" from dock to sea.") {
		t.Errorf("before the press the page says:\n%s", said)
	}
	w.carriedOut(w.browser.Submit(page, action[1], url.Values{"answer": {"done"}}))
	w.await("the page shows the barge at its end", func() bool { return w.pageShows(id, "home") })
	if said := m.ok("log", id); !regexp.MustCompile(`ann .*moved to sea .*answered action ` + number + `, "Sign her papers", with done`).MatchString(said) {
		t.Errorf("satelle log does not say that ann moved it by the answer:\n%s", said)
	}
}
