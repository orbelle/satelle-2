package host

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	letters = `name = "letters"
start = "draft"
[steps.draft]
gates = ["liked"]
pass = "bag"
fail = "aside"
[steps.bag]
queue = "post"
pass = "sent"
[steps.sent]
end = true
[steps.aside]
park = true
[steps.burnt]
end = true
[[route]]
from = ["*"]
to = "aside"
[[route]]
from = ["aside"]
to = "@prior"
[[route]]
from = ["*", "aside"]
to = "burnt"
by = ["editor"]
[gates.liked]
person = "reader"
[queues.post]
workflow = "small"
start = "person"
min = 1
`
	people = "[people]\nann = [\"reader\", \"editor\"]\nbo = []\n"
)

type desk struct {
	*site
	held    *store.Server
	account int64
	a, b    *member
}

func newLetters(t *testing.T) *trial {
	t.Helper()
	w := newSmall(t)
	at := filepath.Join(w.Root, folder)
	write(t, filepath.Join(at, "workflows", "letters.toml"), letters)
	write(t, filepath.Join(at, "workflows", "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\ncarried = \"pass\"\n")
	write(t, filepath.Join(at, "workflows", "rules.toml"), "[workflows]\ndefault = \"letters\"\n")
	config, err := os.ReadFile(filepath.Join(at, configFile))
	must(t, err)
	write(t, filepath.Join(at, configFile), string(config)+people)
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Letters")
	w.apply()
	return w
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{site: newSite(t, cloudtest.Migrated(t))}
	d.Store = blobtest.New(t)
	d.hub = d.StartHub().URL
	w := newLetters(t)
	d.a, d.b = d.member(w, false), d.member(w.clone(), false)
	_, err := d.a.Join(t.Context(), d.a.server, "")
	must(t, err)
	d.held, err = store.OpenServer(t.Context(), d.Setup(cloudtest.Ann), nil, log.New(io.Discard, "", 0))
	must(t, err)
	t.Cleanup(d.held.Close)
	session, err := d.held.SignIn(t.Context(), cloudtest.Ann.Subject, cloudtest.Ann.Email)
	must(t, err)
	who, err := d.held.Session(t.Context(), session)
	must(t, err)
	d.account = who.ID
	return d
}

func (d *desk) send(by string, a cloud.Act) {
	d.t.Helper()
	if len(a.Attachments) != 0 {
		d.a.until("the prime says that it takes files", func() bool {
			hosts, err := d.held.Hosts(d.t.Context(), d.account, "trial")
			prime, found := cloud.PrimeOf(hosts)
			return err == nil && found && prime.Attachments
		})
	}
	must(d.t, d.held.Send(d.t.Context(), store.Account{ID: d.account, Principal: by}, "trial", a))
	d.a.share.hurry.Store(true)
}

func (d *desk) settled(id string) ledger.Event {
	d.t.Helper()
	var found []ledger.Event
	d.a.until(id+" is settled", func() bool {
		events, err := d.held.Events(d.t.Context(), d.account, "trial", 0)
		found = slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Session != id })
		return err == nil && len(found) != 0
	})
	if len(found) != 1 {
		d.t.Fatalf("%d events carry %s", len(found), id)
	}
	return found[0]
}

func (d *desk) refused(id, why string) ledger.Event {
	d.t.Helper()
	e := d.settled(id)
	var said notDone
	must(d.t, json.Unmarshal([]byte(e.Evidence), &said))
	if e.Operation != cloud.OpRefused || !strings.Contains(said.Reason, why) {
		d.t.Errorf("%s: %s %s, and not a refusal with %q", id, e.Operation, e.Evidence, why)
	}
	return e
}

func (m *member) asks(id string) (it engine.Item, asked uint64) {
	m.t.Helper()
	m.until(id+" asks a person", func() bool {
		it, _ = m.item(id)
		m.Book.View(func(_ engine.Applied, state engine.State) {
			for _, open := range state.Items[id].Open {
				if open.Kind == engine.KindPerson {
					asked = open.Event()
				}
			}
		})
		return asked != 0
	})
	return it, asked
}

func TestThePrimeRecordsAnActAsThePersonOnTheWeb(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	it, _ := d.a.asks("sto_1")
	d.send("ann", cloud.Act{ID: "act_stop", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy, Reason: "not now"})
	is := func(e ledger.Event, operation, subject string) {
		t.Helper()
		if e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || e.Operation != operation || e.Subject != subject && subject != "" {
			t.Errorf("AC2: the event is %+v", e)
		}
	}
	e := d.settled("act_stop")
	is(e, engine.OpMoved, "sto_1")
	if !strings.Contains(e.Evidence, "not now") {
		t.Errorf("AC2: the reason is not in the ledger: %s", e.Evidence)
	}
	it, _ = d.a.item("sto_1")
	d.send("ann", cloud.Act{ID: "act_wrong", What: cloud.ActMove, About: "sto_1", To: "sent", For: it.EnteredBy})
	is(d.refused("act_wrong", "the workflow has no route for sto_1 from aside to sent"), cloud.OpRefused, "sto_1")
	d.send("ann", cloud.Act{ID: "act_on", What: cloud.ActMove, About: "sto_1", To: "draft", For: it.EnteredBy})
	is(d.settled("act_on"), engine.OpMoved, "sto_1")
	d.send("ann", cloud.Act{ID: "act_none", What: cloud.ActStart, About: "post"})
	d.refused("act_none", "queue post holds nothing that waits")
	_, asked := d.a.asks("sto_1")
	d.send("ann", cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes, Reason: "I like it"})
	is(d.settled("act_yes"), engine.OpFinished, "sto_1")
	d.a.until("the letter waits in its queue", func() bool { it, _ := d.a.item("sto_1"); return it.Step == "bag" })
	d.send("ann", cloud.Act{ID: "act_start", What: cloud.ActStart, About: "post"})
	is(d.settled("act_start"), engine.OpCreated, "")
	d.a.until("the letter is sent", func() bool { return d.a.ended("sto_1") })
}

func (w *trial) carried(act string) ledger.Event {
	w.t.Helper()
	events, err := w.Log("")
	must(w.t, err)
	events = slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Session != act })
	if len(events) != 1 {
		w.t.Fatalf("%s left the events %+v", act, events)
	}
	return events[0]
}

func TestThePrimeCarriesOutEveryKindOfAct(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	const unknown = "burn"
	for _, kind := range append(slices.Clone(cloud.Kinds), cloud.Kind{Name: unknown}) {
		what := kind.Name
		a := cloud.Act{ID: "act_" + what, By: "ann", What: what}
		if what == cloud.ActMember {
			a.To, a.About, a.At = "joined", "cy", "reader"
		}
		must(t, w.obey(t.Context(), []cloud.Act{a}))
		e := w.carried(a.ID)
		actor, kind := "ann", ledger.KindPerson
		if slices.Contains([]string{cloud.ActLetter, cloud.ActCarried, cloud.ActIssue}, what) {
			actor, kind = satelle.Name, satelle.Kind
		}
		if e.Actor != actor || e.ActorKind != kind || e.Host != cloud.Web {
			t.Errorf("the act %s is in the ledger as %+v", what, e)
		}
		if refused := strings.Contains(e.Evidence, "does not know the act"); refused != (what == unknown) {
			t.Errorf("the act %s is refused as unknown: %t, %s", what, refused, e.Evidence)
		}
	}
}

func TestThePrimeRecordsATalkAndAScheduleAsThePersonOnTheWeb(t *testing.T) {
	t.Parallel()
	m := advising(t)
	m.put(map[string]string{"workflows/tidy.toml": tidy + "on = \"factory\"\n", "scripts/tidy": tidies})
	m.wishes("sto_bell", cy, "A bell")
	obeys := func(a cloud.Act, operation, subject string) ledger.Event {
		t.Helper()
		must(t, m.obey(t.Context(), []cloud.Act{a}))
		e := m.carried(a.ID)
		if e.Operation != operation || e.Subject != subject && subject != "" || e.Actor != a.By || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web {
			t.Errorf("the act %s is in the ledger as %+v", a.ID, e)
		}
		return e
	}
	obeys(cloud.Act{ID: "act_hold", By: "ann", What: cloud.ActSchedule, About: "tidy", To: cloud.ScheduleHold, Reason: "wait"}, engine.OpScheduleHeld, "tidy")
	obeys(cloud.Act{ID: "act_unhold", By: "ann", What: cloud.ActSchedule, About: "tidy", To: cloud.ScheduleUnhold}, engine.OpScheduleReleased, "tidy")
	task := obeys(cloud.Act{ID: "act_start", By: "ann", What: cloud.ActSchedule, About: "tidy", To: cloud.ScheduleStart}, engine.OpCreated, "").Subject
	if run := m.runOf(task); run == nil || run.Schedule != "tidy" {
		t.Errorf("the schedule started %s with the run %+v", task, run)
	}

	word := obeys(cloud.Act{ID: "act_talk", By: "cy", What: cloud.ActTalk, About: "sto_bell", Reason: "It rings."}, engine.OpTalkSaid, "sto_bell").Sequence
	turn, err := m.Book.TalkBegin("sto_bell", word, "", "adviser", satelle)
	must(t, err)
	must(t, m.Book.TalkAnswer("sto_bell", turn, "One.", []engine.NewStory{{ID: "sto_gong", Created: engine.Created{Title: "a gong", Repository: "child"}}}, satelle))
	worded := obeys(cloud.Act{ID: "act_wording", By: "cy", What: cloud.ActWording, About: "sto_bell", To: "sto_gong", For: m.talkOf("sto_bell").Drafts[0].Worded, Story: &cloud.Story{Title: "a loud gong"}}, engine.OpTalkWorded, "sto_bell").Sequence
	obeys(cloud.Act{ID: "act_raise", By: "ann", What: cloud.ActRaise, About: "sto_bell", To: "sto_gong", For: worded}, engine.OpCreated, "sto_gong")
}

func TestAnAnswerOnTheWebIsTheResultOfAStepThatAsksInWords(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.edit("workflows/letters.toml", "gates = [\"liked\"]\n", "person = \"reader\"\nquestion = \"Is {title} good?\"\nyes = \"It is posted.\"\nno = \"It is set aside.\"\n")
	git(t, d.a.Root, "commit", "--quiet", "-am", "Ask at the step")
	d.a.apply()
	d.a.serve()
	for _, c := range []struct{ id, act, answer, to string }{{"sto_1", "act_yes", cloud.Yes, "bag"}, {"sto_2", "act_no", cloud.No, "aside"}} {
		d.a.raise(c.id)
		_, asked := d.a.asks(c.id)
		d.send("ann", cloud.Act{ID: c.act, What: cloud.ActAnswer, About: c.id, For: asked, Answer: c.answer, Reason: "I read it"})
		if e := d.settled(c.act); e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || e.Operation != engine.OpFinished || !strings.Contains(e.Evidence, "I read it") {
			t.Errorf("the answer %s is %+v", c.answer, e)
		}
		d.a.until(c.id+" is at "+c.to, func() bool { it, _ := d.a.item(c.id); return it.Step == c.to })
	}
	if !slices.ContainsFunc(d.a.events0(), func(e ledger.Event) bool {
		return e.Subject == "sto_2" && e.Operation == engine.OpMoved && strings.Contains(e.Evidence, "I read it")
	}) {
		t.Error("the move after no does not hold its reason")
	}
}

func TestThePrimeRecordsEachChangeOfAMemberWithWhoDidIt(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.edit("satelle.toml", people, "[roles]\nreader = []\neditor = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nuser = [\"ask\", \"follow\"]\n"+people)
	git(t, d.a.Root, "commit", "--quiet", "-am", "Describe the roles")
	d.a.apply()
	d.a.serve()
	d.a.until("the server knows the roles", func() bool {
		crew, err := d.held.Members(t.Context(), d.account, "trial")
		return err == nil && len(crew.Roles) == 3
	})
	invite := func(name string) string {
		t.Helper()
		secret, err := d.held.Invite(t.Context(), d.account, "trial", name+"@example.com", name, "user", false)
		must(t, err)
		return secret
	}
	invite("dee")
	crew, err := d.held.Members(t.Context(), d.account, "trial")
	must(t, err)
	must(t, d.held.Withdraw(t.Context(), d.account, "trial", crew.Invitations[0].ID))
	secret := invite("cy")
	session, err := d.held.SignIn(t.Context(), "sub-cy", "cy@example.com")
	must(t, err)
	cy, err := d.held.Session(t.Context(), session)
	must(t, err)
	_, err = d.held.Accept(t.Context(), cy.ID, secret)
	must(t, err)
	must(t, d.held.SetRole(t.Context(), d.account, "trial", "cy", "editor"))
	must(t, d.held.TakeOut(t.Context(), d.account, "trial", "cy"))
	_, err = d.held.AddReader(t.Context(), d.account, "trial", "looker")
	must(t, err)
	must(t, d.held.TakeOut(t.Context(), d.account, "trial", "looker"))
	d.a.share.hurry.Store(true)
	want := []string{
		"ann member.invited dee user ", "ann member.withdrawn dee user ", "ann member.invited cy user ",
		"cy member.joined cy user ", "ann member.changed cy editor user", "ann member.left cy  editor",
		"ann member.joined looker   reader", "ann member.left looker   reader",
	}
	var got []string
	d.a.until("each change is in the ledger", func() bool {
		got = nil
		for _, e := range d.a.events0() {
			if !strings.HasPrefix(e.Operation, "member.") {
				continue
			}
			var m staff.Membership
			must(t, json.Unmarshal([]byte(e.Evidence), &m))
			said := []string{e.Actor, e.Operation, m.Who, m.Role, m.Was}
			if m.Service && m.Reader {
				said = append(said, "reader")
			}
			got = append(got, strings.Join(said, " "))
			if e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || strings.Contains(e.Evidence, "@") {
				t.Fatalf("the event is %+v", e)
			}
		}
		return len(got) >= len(want)
	})
	d.send("ann", cloud.Act{ID: "act_none", What: cloud.ActStart, About: "post"})
	d.settled("act_none")
	if !slices.Equal(got, want) || len(slices.DeleteFunc(d.a.events0(), func(e ledger.Event) bool { return !strings.HasPrefix(e.Operation, "member.") })) != len(want) {
		t.Errorf("the ledger says\n%s\nand not\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAContributorAddedOnTheWebIsRecordedAsAddedByThatPerson(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.edit("satelle.toml", people, "[roles]\nreader = []\neditor = [\"change\", \"see\", \"answer\", \"manage\"]\nwriter = [\"contribute\"]\n[people]\nann = [\"reader\", \"editor\"]\nbo = [\"writer\"]\ncy = [\"writer\"]\n")
	git(t, d.a.Root, "commit", "--quiet", "-am", "Describe the roles")
	d.a.apply()
	d.a.serve()
	d.a.raise("sto_1")
	asks := func(by, id, to, name string) {
		t.Helper()
		d.send(by, cloud.Act{ID: id, What: cloud.ActContributor, About: "sto_1", To: to, At: name})
	}
	is := func(id, by, role, operation, who string, want ...string) {
		t.Helper()
		e := d.settled(id)
		var said struct{ Who, ByRole string }
		must(t, json.Unmarshal([]byte(e.Evidence), &said))
		if e.Actor != by || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || e.Operation != operation || e.Subject != "sto_1" || said.Who != who || said.ByRole != role {
			t.Errorf("%s: the event is %+v", id, e)
		}
		if it, _ := d.a.item("sto_1"); !slices.Equal(it.Contributors(), want) {
			t.Errorf("%s: the contributors are %q, and not %q", id, it.Contributors(), want)
		}
	}
	asks("bo", "act_self", cloud.ContributorAdd, "bo")
	d.refused("act_self", "ann can add them to sto_1")
	asks("ann", "act_bo", cloud.ContributorAdd, "bo")
	is("act_bo", "ann", "editor", engine.OpContributorAdded, "bo", "ann", "bo")
	asks("bo", "act_cy", cloud.ContributorAdd, "cy")
	is("act_cy", "bo", "writer", engine.OpContributorAdded, "cy", "ann", "bo", "cy")
	d.send("bo", cloud.Act{ID: "act_hold", What: cloud.ActHold, About: "sto_1", Reason: "no paper"})
	if e := d.settled("act_hold"); e.Operation != engine.OpPaused || e.Actor != "bo" {
		t.Errorf("the hold of a contributor is %+v", e)
	}
	asks("cy", "act_out", cloud.ContributorOut, "bo")
	is("act_out", "cy", "writer", engine.OpContributorRemoved, "bo", "ann", "cy")
	d.send("bo", cloud.Act{ID: "act_off", What: cloud.ActUnhold, About: "sto_1"})
	d.refused("act_off", "ann or cy can add them to sto_1")
}

func TestAnActSentWithoutTheRightIsRefusedByThePrime(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	it, asked := d.a.asks("sto_1")
	d.send("eve", cloud.Act{ID: "act_eve", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy})
	if e := d.refused("act_eve", "eve is not one of the people of this factory"); e.Actor != "eve" {
		t.Errorf("AC3: the refusal is of %s", e.Actor)
	}
	d.send("bo", cloud.Act{ID: "act_burn", What: cloud.ActMove, About: "sto_1", To: "burnt", For: it.EnteredBy})
	d.refused("act_burn", "is for editor, and bo is not one")
	d.send("bo", cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes})
	d.refused("act_yes", "is for the person reader to answer, and bo is not")
	if now, _ := d.a.item("sto_1"); now.EnteredBy != it.EnteredBy || len(now.Open) != 1 {
		t.Errorf("AC3: the story was changed: %+v", now)
	}
}

func TestThePrimeRecordsAnAnswerToAnActionFromTheWeb(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	conceal("the-word-of-the-gate")
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	d.a.asks("sto_1")
	c := engine.Call{Kind: engine.CallDo, Title: "Open an account", Reason: "The bank asks for a person.", Steps: []string{"Go there"}, Value: "the number"}
	action, err := d.a.Book.Ask("sto_1", c, engine.Client("an AI client", "ann"))
	must(t, err)
	reply := func(by, id, answer, note string) {
		d.send(by, cloud.Act{ID: id, What: cloud.ActReply, About: "sto_1", For: action, Answer: answer, Reason: note, Attachments: []ledger.Attachment{attachmentOf("the-word-of-the-gate.png", "a door")}})
	}
	reply("eve", "act_eve", engine.ReplyDone, "7")
	d.refused("act_eve", "eve is not one of the people of this factory")
	reply("ann", "act_mute", engine.ReplyBack, "")
	d.refused("act_mute", "sent back with a note")
	reply("ann", "act_odd", "1", "")
	d.refused("act_odd", "does not answer action")
	if it, _ := d.a.item("sto_1"); it.Call == nil || it.Call.ID != action {
		t.Fatalf("a refused answer changed the action: %+v", it.Call)
	}
	reply("ann", "act_done", engine.ReplyDone, "it is the-word-of-the-gate")
	e := d.settled("act_done")
	if e.Operation != engine.OpReplied || e.Subject != "sto_1" || e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || !strings.Contains(e.Evidence, "it is ") || strings.Contains(e.Evidence, "the-word-of-the-gate") {
		t.Errorf("the event is %+v", e)
	}
	it, _ := d.a.item("sto_1")
	if it.Call != nil {
		t.Errorf("the action is still open: %+v", it.Call)
	}
	if door := attachmentOf("•••.png", "a door"); len(it.Attached) != 1 || it.Attached[0].SHA256 != door.SHA256 || strings.Contains(it.Attached[0].Name, "the-word") || it.Attached[0].Event != e.Sequence {
		t.Errorf("the story holds the attachments %+v", it.Attached)
	}
	reply("bo", "act_late", engine.ReplyCannot, "")
	d.refused("act_late", "there is no open action")
}

func TestThePrimeRecordsWhatCameWithTheAnswerToAGate(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	conceal("the-word-of-the-door")
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	_, asked := d.a.asks("sto_1")
	d.send("ann", cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes, Reason: "as shown", Attachments: []ledger.Attachment{attachmentOf("the-word-of-the-door.png", "a door")}})
	e := d.settled("act_yes")
	it, err := d.a.item("sto_1")
	must(t, err)
	if door := attachmentOf("", "a door"); e.Operation != engine.OpFinished || len(it.Attached) != 1 || it.Attached[0].SHA256 != door.SHA256 || it.Attached[0].Name != "[hidden].png" || it.Attached[0].Event != e.Sequence {
		t.Errorf("after %+v the story holds the attachments %+v", e, it.Attached)
	}
}

func TestAPersonTakesAnAttachmentAwayFromTheWeb(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	d.send("ann", cloud.Act{ID: "act_tell", What: cloud.ActTell, About: "sto_1", Reason: "look", Attachments: []ledger.Attachment{attachmentOf("door.png", "a door"), attachmentOf("gate.png", "a gate")}})
	told := d.settled("act_tell").Sequence
	detach := func(by, id, name string) {
		d.send(by, cloud.Act{ID: id, What: cloud.ActDetach, About: "sto_1", For: told, At: name})
	}
	detach("eve", "act_eve", "door.png")
	d.refused("act_eve", "eve is not one of the people of this factory")
	detach("ann", "act_odd", "wall.png")
	d.refused("act_odd", "no attachment \"wall.png\" came to sto_1")
	detach("ann", "act_away", "door.png")
	e := d.settled("act_away")
	if e.Operation != engine.OpAttachmentRemoved || e.Actor != "ann" || e.Subject != "sto_1" || e.Host != cloud.Web {
		t.Errorf("the event is %+v", e)
	}
	it, err := d.a.item("sto_1")
	must(t, err)
	if left := it.ForWork(); len(left) != 1 || left[0].Name != "gate.png" {
		t.Errorf("work is given %+v", left)
	}
	if _, err := d.a.Attachment(t.Context(), "sto_1", told, "door.png"); err == nil || !strings.Contains(err.Error(), "was taken away by ann") {
		t.Errorf("what was taken away is had: %v", err)
	}
}

func TestAnAnswerIsTakenBackFromTheWeb(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	conceal("the-word-of-the-yard")
	d := newDesk(t)
	d.a.raise("sto_1")
	c := engine.Call{Kind: engine.CallDo, Title: "Open an account", Reason: "The bank asks for a person.", Steps: []string{"Go there"}}
	action, err := d.a.Book.Ask("sto_1", c, engine.Client("an AI client", "ann"))
	must(t, err)
	reply := func(by, id string) {
		d.send(by, cloud.Act{ID: id, What: cloud.ActReply, About: "sto_1", For: action, Answer: engine.ReplyDone})
	}
	back := func(by, id string, answer uint64) {
		d.send(by, cloud.Act{ID: id, What: cloud.ActTakeBack, About: "sto_1", For: answer, Reason: "not the-word-of-the-yard"})
	}
	open := func(when string) {
		t.Helper()
		if it, _ := d.a.item("sto_1"); it.Call == nil || it.Call.ID != action || it.Call.For != engine.ForPerson {
			t.Fatalf("%s the action stands as %+v", when, it.Call)
		}
	}
	reply("ann", "act_early")
	must(t, d.held.TakeBack(t.Context(), store.Account{ID: d.account, Principal: "ann"}, "trial", "act_early"))
	d.a.serve()
	early := d.settled("act_early")
	var said notDone
	must(t, json.Unmarshal([]byte(early.Evidence), &said))
	if early.Operation != cloud.OpTakenBack || early.Actor != "ann" || early.Subject != "sto_1" || said.For != action || said.Answer != engine.ReplyDone || said.Sent.IsZero() || said.BackBy != "ann" || said.BackAt.Before(said.Sent) {
		t.Errorf("the answer that no machine took is in the ledger as %+v", early)
	}
	reply("ann", "act_done")
	given := d.settled("act_done")
	if n := len(slices.DeleteFunc(d.a.events0(), func(e ledger.Event) bool { return e.Operation != engine.OpReplied })); n != 1 {
		t.Fatalf("%d answers are in the ledger, also the one that no machine took", n)
	}
	back("eve", "act_eve", given.Sequence)
	d.refused("act_eve", "eve is not one of the people of this factory")
	back("ann", "act_other", given.Sequence+100)
	d.refused("act_other", "sto_1 has no answer")
	must(t, d.a.obey(t.Context(), []cloud.Act{{ID: "act_client", By: "an AI client", Person: "ann", What: cloud.ActTakeBack, About: "sto_1", For: given.Sequence}}))
	d.a.until("an AI client is refused", func() bool {
		return slices.ContainsFunc(d.a.events0(), func(e ledger.Event) bool {
			return e.Session == "act_client" && e.Operation == cloud.OpRefused && strings.Contains(e.Evidence, "an answer is taken back by the operator")
		})
	})
	back("bo", "act_back", given.Sequence)
	e := d.settled("act_back")
	if e.Operation != engine.OpTakenBack || e.Subject != "sto_1" || e.Actor != "bo" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || !strings.Contains(e.Evidence, `"Reason":"not `) || strings.Contains(e.Evidence, "the-word-of-the-yard") {
		t.Errorf("the event is %+v", e)
	}
	open("after bo took it back")

	must(t, d.a.Reply(action, engine.ReplyCannot, "", ann))
	back("ann", "act_shell", d.a.Answered(action).Event)
	d.settled("act_shell")
	open("after an answer from a shell was taken back")

	follows := cloud.Act{ID: "act_follows", By: "bo", What: cloud.ActTakeBack, About: "sto_1", To: "act_first"}
	if err := d.a.obey(t.Context(), []cloud.Act{follows}); err == nil || !strings.Contains(err.Error(), "not in the ledger yet") {
		t.Errorf("a taking back that comes before its answer says %v", err)
	}
	reply("ann", "act_first")
	d.settled("act_first")
	must(t, d.held.TakeBack(t.Context(), store.Account{ID: d.account, Principal: "bo"}, "trial", "act_first"))
	d.a.share.hurry.Store(true)
	if e := d.settled(cloud.BackOf("act_first")); e.Operation != engine.OpTakenBack || e.Actor != "bo" {
		t.Errorf("an answer that a machine had is taken back by %+v", e)
	}
	open("after the page took it back")

	reply("ann", "act_again")
	again := d.settled("act_again").Sequence
	_, asked := d.a.asks("sto_1")
	d.send("ann", cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes})
	at, err := time.Parse(time.RFC3339Nano, d.settled("act_yes").At)
	must(t, err)
	back("ann", "act_late", again)
	d.refused("act_late", "cannot be taken back: gate liked had its result at "+at.Format(time.RFC3339))
}

func TestAnActForAStepThatWasLeftOrWithNoStepIsRefused(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	it, asked := d.a.asks("sto_1")
	must(t, d.a.Book.Move("sto_1", "aside", "", "stop", ann))
	aside, _ := d.a.item("sto_1")
	for id, a := range map[string]cloud.Act{
		"act_old_move": {What: cloud.ActMove, To: "burnt", For: it.EnteredBy}, "act_no_move": {What: cloud.ActMove, To: "burnt"},
		"act_old_answer": {What: cloud.ActAnswer, Answer: cloud.Yes, For: asked}, "act_no_answer": {What: cloud.ActAnswer, Answer: cloud.Yes},
	} {
		a.ID, a.About = id, "sto_1"
		d.send("ann", a)
		d.refused(id, "sto_1 is now at aside")
	}
	if now, _ := d.a.item("sto_1"); now.EnteredBy != aside.EnteredBy {
		t.Errorf("AC4: the story moved to %s", now.Step)
	}
}

func TestTheNextPrimeDoesWhatTheLastOneDidNotSendAndOnlyOnce(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.raise("sto_1")
	must(t, d.a.send(t.Context()))
	_, err := d.b.Join(t.Context(), d.b.server, "")
	must(t, err)
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'", "UPDATE cloud.hosts SET serves = clock_timestamp()")
	it, _ := d.a.item("sto_1")
	act := cloud.Act{ID: "act_stop", By: "ann", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy}
	d.send("ann", act)
	must(t, d.a.obey(t.Context(), []cloud.Act{act}))
	if now, _ := d.a.item("sto_1"); now.Step != "aside" {
		t.Fatalf("the first prime did not do it: %s", now.Step)
	}
	d.b.serve()
	d.settled("act_stop")
	n := len(byOthers(d.b.events0()))
	must(t, d.b.obey(t.Context(), []cloud.Act{act, act}))
	act.Back = true
	must(t, d.b.obey(t.Context(), []cloud.Act{act}))
	if now := len(byOthers(d.b.events0())); now != n {
		t.Errorf("AC4: an act that is in the ledger made %d more events", now-n)
	}
	d.a.serve()
	d.a.until("both hold one ledger", func() bool { return slices.Equal(d.a.events0(), d.b.events0()) })
	if e := d.settled("act_stop"); e.Operation != engine.OpMoved {
		t.Errorf("AC4: the event is %+v", e)
	}
}

func TestWhatWasTakenBackIsNotDoneAndTheLedgerSaysSo(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	it, err := w.item("sto_1")
	must(t, err)
	must(t, w.obey(t.Context(), []cloud.Act{{ID: "act_stop", By: "ann", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy, Back: true}}))
	events, err := w.store.Read(0)
	must(t, err)
	if e := events[len(events)-1]; e.Operation != cloud.OpTakenBack || e.Session != "act_stop" || e.Subject != "sto_1" || e.Host != cloud.Web || e.Actor != "ann" {
		t.Errorf("AC5: the ledger says %+v", e)
	}
	if now, _ := w.item("sto_1"); now.Step != "draft" {
		t.Errorf("AC5: it was done all the same: %s", now.Step)
	}
}

func created(events []ledger.Event) (n int) {
	for _, e := range events {
		if e.Operation == engine.OpCreated {
			n++
		}
	}
	return n
}

func TestAStoryFromTheWebIsJudgedAsStoryNewDoes(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	conceal("the-word-of-the-door")
	d := newDesk(t)
	d.a.serve()
	d.send("ann", cloud.Act{ID: "act_new", What: cloud.ActNew, Story: &cloud.Story{Title: "Dear the-word-of-the-door", Text: "It is the-word-of-the-door.", Category: "letter",
		Tags: []string{"for:the-word-of-the-door", "short"}, Repository: "child"}})
	e := d.settled("act_new")
	if e.Operation != engine.OpCreated || e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || !strings.HasPrefix(e.Subject, "sto_") {
		t.Fatalf("AC2: the event is %+v", e)
	}
	it, err := d.a.item(e.Subject)
	must(t, err)
	if strings.Contains(e.Evidence, "the-word-of-the-door") || !strings.HasPrefix(it.Title, "Dear ") || it.Category != "letter" || it.Repository != "child" || len(it.Tags) != 2 || it.Tags[1] != "short" {
		t.Errorf("AC2: the story is %+v", it)
	}
	d.send("ann", cloud.Act{ID: "act_bare", What: cloud.ActNew, Story: &cloud.Story{Text: "no title"}})
	d.refused("act_bare", "title is missing")
	d.send("ann", cloud.Act{ID: "act_moon", What: cloud.ActNew, Story: &cloud.Story{Title: "Far", Repository: "moon"}})
	if e := d.refused("act_moon", `repository "moon" is not in satelle.toml`); !strings.Contains(e.Evidence, `"Title":"Far"`) {
		t.Errorf("AC2: the ledger does not say which story was refused: %s", e.Evidence)
	}
	d.send("ann", cloud.Act{ID: "act_empty", What: cloud.ActNew})
	d.refused("act_empty", "this act holds no story")
	d.send("eve", cloud.Act{ID: "act_eve", What: cloud.ActNew, Story: &cloud.Story{Title: "Mine"}})
	d.refused("act_eve", "eve is not one of the people of this factory")
	d.send("ann", cloud.Act{ID: "act_next", What: cloud.ActNew, Story: &cloud.Story{Title: "Next"}})
	if e := d.settled("act_next"); e.Operation != engine.OpCreated {
		t.Errorf("AC2: after the refusals the next act is %+v", e)
	}
	if n := created(d.a.events0()); n != 2 {
		t.Errorf("AC2: %d stories were made", n)
	}
}

func TestARequestOfAClientAskedAgainLeadsToTheFirst(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	w.edit("workflows/rules.toml", "[workflows]", "[requests]\nworkflow = \"letters\"\n[workflows]")
	git(t, w.Root, "commit", "--quiet", "-am", "Take requests")
	w.apply()
	ask := func(id, text string) cloud.Act {
		return cloud.Act{ID: id, By: "Claude for ann", Person: "ann", What: cloud.ActRequest, Story: &cloud.Story{Text: text, Source: "mail", Link: "https://mail.example/1"}}
	}
	one, two := ask("act_one", " \r\nA letter to bo\r\nabout rain "), ask("act_two", "Something else")
	one.Attachments, two.Attachments = []ledger.Attachment{attachmentOf("one.png", "rain")}, []ledger.Attachment{attachmentOf("two.png", "sun")}
	must(t, w.obey(t.Context(), []cloud.Act{one, one, two, two}))
	events, err := w.store.Read(0)
	must(t, err)
	first, last := events[len(events)-2], events[len(events)-1]
	if created(events) != 1 || first.Session != "act_one" || first.Actor != "Claude for ann" || last.Session != "act_two" || last.Operation == cloud.OpRefused || last.Subject != first.Subject {
		t.Fatalf("%d stories were made, and the acts are settled by %+v and %+v", created(events), first, last)
	}
	var again askedAgain
	must(t, json.Unmarshal([]byte(last.Evidence), &again))
	it, err := w.item(first.Subject)
	must(t, err)
	if len(it.Attached) != 2 || it.Attached[0].Attachment != one.Attachments[0] || it.Attached[1].Attachment != two.Attachments[0] || !slices.Equal(again.Attachments, two.Attachments) {
		t.Errorf("the request holds the attachments %+v, and the second act says %+v", it.Attached, again)
	}
	if it.Title != "A letter to bo" || it.Text != one.Story.Text || it.Workflow != "letters" || it.Raised.For != "ann" {
		t.Errorf("the request is %+v", it)
	}
}

func TestAStoryAboveTheLimitOfTheBacklogIsRefusedWithTheReason(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	w.edit("workflows/rules.toml", "[workflows]", "[waiting]\nmin = 1\nmax = 1\nlast = \"2d\"\nwindow = \"1d\"\n[workflows]")
	git(t, w.Root, "commit", "--quiet", "-am", "Limit the backlog")
	w.apply()
	one := cloud.Act{ID: "act_one", By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "one"}}
	two := cloud.Act{ID: "act_two", By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "two"}}
	must(t, w.obey(t.Context(), []cloud.Act{one, one, two, two}))
	events, err := w.store.Read(0)
	must(t, err)
	last := events[len(events)-1]
	if created(events) != 1 || last.Session != "act_two" || last.Operation != cloud.OpRefused || last.Subject != "" || !strings.Contains(last.Evidence, "no new story is taken: ") {
		t.Errorf("AC2: %d stories were made, and the ledger ends with %+v", created(events), last)
	}
}

func TestAStoryIsChangedFromTheWebWhenReviseAllowsIt(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	it, _ := d.a.asks("sto_1")
	wording := &cloud.Story{Title: "Another", Text: "again", Category: "note", Tags: []string{"new"}, Repository: "child"}
	d.send("ann", cloud.Act{ID: "act_early", What: cloud.ActChange, About: "sto_1", For: it.Worded, Story: wording})
	if e := d.refused("act_early", "sto_1 cannot be revised while gate liked is under way"); e.Subject != "sto_1" {
		t.Errorf("AC3: the refusal is about %q", e.Subject)
	}
	must(t, d.a.Book.Move("sto_1", "aside", "", "stop", ann))
	d.send("ann", cloud.Act{ID: "act_change", What: cloud.ActChange, About: "sto_1", For: it.Worded, Story: wording})
	if e := d.settled("act_change"); e.Operation != engine.OpReworded || e.Actor != "ann" || e.Host != cloud.Web {
		t.Errorf("AC3: the event is %+v", e)
	}
	if now, _ := d.a.item("sto_1"); now.Title != "Another" || now.Text != "again" || now.Category != "note" || !slices.Equal(now.Tags, []string{"new"}) {
		t.Errorf("AC3: the story is %+v", now)
	}
	d.send("ann", cloud.Act{ID: "act_late", What: cloud.ActChange, About: "sto_1", For: it.Worded, Story: wording})
	d.refused("act_late", "sto_1 was changed since this was asked")
	now, _ := d.a.item("sto_1")
	d.send("ann", cloud.Act{ID: "act_house", What: cloud.ActChange, About: "sto_1", For: now.Worded, Story: &cloud.Story{Title: "Another", Repository: "factory"}})
	d.refused("act_house", "only a story that has not left step draft is given another")
}

func TestAStoryAtItsFirstStepIsGivenAnotherRepository(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	it, err := w.item("sto_1")
	must(t, err)
	must(t, w.obey(t.Context(), []cloud.Act{{ID: "act_house", By: "ann", What: cloud.ActChange, About: "sto_1", For: it.Worded, Story: &cloud.Story{Title: "one", Repository: "factory"}}}))
	if now, _ := w.item("sto_1"); now.Repository != "factory" {
		t.Errorf("AC3: the story is for %q", now.Repository)
	}
}

func TestASettingFromTheWebIsRecordedAsThePersonOnceAndHoldsOnTheMachine(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	must(t, w.takeSettings(t.Context()))
	name := hostname()
	act := func(id, at string, pairs ...string) cloud.Act {
		a := cloud.Act{ID: id, By: "ann", What: cloud.ActSetting, About: cloud.AboutMachine(name), At: at, Reason: "it is hot"}
		for _, pair := range pairs {
			key, to, _ := strings.Cut(pair, "=")
			a.Settings = append(a.Settings, cloud.Setting{Key: key, To: to})
		}
		return a
	}
	last := func() (e ledger.Event, count int) {
		events, err := w.Log("")
		must(t, err)
		return events[len(events)-1], len(events)
	}
	set := act("act_set", name, "max_stories=1")
	must(t, w.obey(t.Context(), []cloud.Act{set}))
	e, before := last()
	if e.Operation != engine.OpRunningSet || e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || e.Session != "act_set" {
		t.Errorf("the event is %+v", e)
	}
	if items := w.on(name).Machine.Most; items != 1 {
		t.Errorf("the machine takes %d", items)
	}
	must(t, w.obey(t.Context(), []cloud.Act{set}))
	if _, after := last(); after != before {
		t.Errorf("handed out twice, the act left %d events more", after-before)
	}
	must(t, w.obey(t.Context(), []cloud.Act{act("act_old", name, "machine.load.cpu=80")}))
	if e, _ := last(); e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "machine_type says by which limits") {
		t.Errorf("a setting of before is answered with %+v", e)
	}
	must(t, w.obey(t.Context(), []cloud.Act{act("act_back", name, "max_stories=")}))
	if e, _ := last(); e.Operation != engine.OpRunningSet {
		t.Errorf("taking it back is answered with %+v", e)
	}
	if _, own := w.inForce(Config{}).Own(engine.RunningMax, name); own {
		t.Error("the value of the machine was not taken back")
	}
}

func (d *desk) client() (send func(cloud.Act), takeBack func(id string)) {
	d.t.Helper()
	ctx, ann := d.t.Context(), store.Account{ID: d.account, Principal: "ann"}
	code, err := d.held.Allow(ctx, d.account, "Claude", "client", "https://client.example/back", "challenge")
	must(d.t, err)
	tokens, err := d.held.RedeemCode(ctx, code, "client", "https://client.example/back", "challenge")
	must(d.t, err)
	c, _, err := d.held.Client(ctx, tokens.Access)
	must(d.t, err)
	must(d.t, d.held.LetChange(ctx, d.account, c.ID, "trial", true))
	return func(a cloud.Act) {
			d.t.Helper()
			must(d.t, d.held.SendFor(ctx, c.ID, ann, "Claude for ann", "trial", a, false))
			d.a.share.hurry.Store(true)
		}, func(id string) {
			d.t.Helper()
			must(d.t, d.held.TakeBackFor(ctx, c.ID, ann, "Claude for ann", "trial", id))
		}
}

func ofClient(t *testing.T, e ledger.Event, operation string) {
	t.Helper()
	if e.Actor != "Claude for ann" || e.ActorKind != ledger.KindAgent || e.Host != cloud.Web || e.Operation != operation {
		t.Errorf("AC3: the event is %+v", e)
	}
}

func TestAClientsActMeetsTheRulesOfThePages(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	send, takeBack := d.client()
	d.a.edit("workflows/letters.toml", `start = "person"`, `start = "orchestrator"`)
	git(t, d.a.Root, "commit", "--quiet", "-am", "The orchestrator starts it")
	d.a.apply()
	d.a.raise("sto_1")
	must(t, d.a.Book.Move("sto_1", "aside", "", "stop", ann))
	send(cloud.Act{ID: "act_early", What: cloud.ActNew, Story: &cloud.Story{Title: "Never"}})
	takeBack("act_early")
	d.a.serve()
	it, _ := d.a.item("sto_1")
	send(cloud.Act{ID: "act_change", What: cloud.ActChange, About: "sto_1", For: it.Worded, Story: &cloud.Story{Title: "Another", Repository: "child"}})
	ofClient(t, d.settled("act_change"), engine.OpReworded)
	send(cloud.Act{ID: "act_late", What: cloud.ActChange, About: "sto_1", For: it.Worded, Story: &cloud.Story{Title: "Late", Repository: "child"}})
	d.refused("act_late", "sto_1 was changed since this was asked")
	send(cloud.Act{ID: "act_on", What: cloud.ActMove, About: "sto_1", To: "draft", For: it.EnteredBy})
	ofClient(t, d.settled("act_on"), engine.OpMoved)
	it, asked := d.a.asks("sto_1")
	send(cloud.Act{ID: "act_wrong", What: cloud.ActMove, About: "sto_1", To: "sent", For: it.EnteredBy})
	d.refused("act_wrong", "the workflow has no route for sto_1 from draft to sent")
	send(cloud.Act{ID: "act_burn", What: cloud.ActMove, About: "sto_1", To: "burnt", For: it.EnteredBy})
	d.refused("act_burn", "is for editor, and Claude for ann is not one")
	send(cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes})
	d.refused("act_yes", "is for the person reader to answer, and Claude for ann is not")
	send(cloud.Act{ID: "act_new", What: cloud.ActNew, Story: &cloud.Story{Title: "Fresh", Repository: "child"}})
	made := d.settled("act_new")
	ofClient(t, made, engine.OpCreated)
	if fresh, err := d.a.item(made.Subject); err != nil || fresh.Title != "Fresh" {
		t.Errorf("AC1: the story is %+v %v", fresh, err)
	}
	send(cloud.Act{ID: "act_moon", What: cloud.ActNew, Story: &cloud.Story{Title: "Far", Repository: "moon"}})
	d.refused("act_moon", `repository "moon" is not in satelle.toml`)
	send(cloud.Act{ID: "act_none", What: cloud.ActStart, About: "post"})
	d.refused("act_none", "queue post holds nothing that waits")
	d.send("ann", cloud.Act{ID: "act_like", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes})
	d.a.until("the letter waits in its queue", func() bool { it, _ := d.a.item("sto_1"); return it.Step == "bag" })
	send(cloud.Act{ID: "act_start", What: cloud.ActStart, About: "post"})
	ofClient(t, d.settled("act_start"), engine.OpCreated)
	if slices.ContainsFunc(d.a.events0(), func(e ledger.Event) bool { return e.Session == "act_early" }) {
		t.Error("AC1: an act that was taken back before a machine took it is in the ledger")
	}
}

func TestAnActOfAClientIsRecordedAsTheClientForThePerson(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	it, err := w.item("sto_1")
	must(t, err)
	act := func(id string) cloud.Act {
		return cloud.Act{ID: id, By: "Claude for ann", Person: "ann", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy}
	}
	back, theirs, stranger, wrong := act("act_back"), act("act_theirs"), act("act_eve"), act("act_wrong")
	back.Back, back.BackBy = true, "Claude for ann"
	theirs.Back, theirs.BackBy = true, "ann"
	stranger.By, stranger.Person = "Claude for eve", "eve"
	wrong.To = "sent"
	must(t, w.obey(t.Context(), []cloud.Act{back, theirs, wrong, act("act_move"), stranger}))
	events, err := w.store.Read(0)
	must(t, err)
	last := events[len(events)-5:]
	for i, want := range []struct{ operation, reason string }{{cloud.OpTakenBack, "Claude for ann took it back"}, {cloud.OpTakenBack, "ann took it back"},
		{cloud.OpRefused, "has no route"}, {engine.OpMoved, ""}} {
		ofClient(t, last[i], want.operation)
		if !strings.Contains(last[i].Evidence, want.reason) {
			t.Errorf("AC3: the ledger does not say %q: %s", want.reason, last[i].Evidence)
		}
	}
	if e := last[4]; e.Actor != "Claude for eve" || e.ActorKind != ledger.KindAgent || e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "eve is not one of the people of this factory") {
		t.Errorf("AC1: a client of somebody whom the factory does not name: %+v", e)
	}
}

func TestAHoldFromTheWebIsRecordedAsThePersonWithTheReason(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	d.a.asks("sto_1")
	asks := func(by, id, what, reason string) {
		t.Helper()
		d.send(by, cloud.Act{ID: id, What: what, About: "sto_1", Reason: reason})
	}
	is := func(id, operation, reason string, held bool) {
		t.Helper()
		e := d.settled(id)
		var said struct{ Reason string }
		must(t, json.Unmarshal([]byte(e.Evidence), &said))
		if e.Actor != "bo" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || e.Operation != operation || e.Subject != "sto_1" || said.Reason != reason {
			t.Errorf("%s: the event is %+v", id, e)
		}
		if it, _ := d.a.item("sto_1"); (it.Paused != nil) != held {
			t.Errorf("%s: the story is on hold: %+v", id, it.Paused)
		}
	}
	asks("eve", "act_eve", cloud.ActHold, "mine")
	d.refused("act_eve", "eve is not one of the people of this factory")
	asks("bo", "act_early", cloud.ActUnhold, "")
	d.refused("act_early", "sto_1 is not on hold")
	asks("bo", "act_hold", cloud.ActHold, "no paper")
	is("act_hold", engine.OpPaused, "no paper", true)
	asks("bo", "act_twice", cloud.ActHold, "no ink")
	d.refused("act_twice", "sto_1 is already on hold")
	asks("eve", "act_eve_off", cloud.ActUnhold, "")
	d.refused("act_eve_off", "eve is not one of the people of this factory")
	if it, _ := d.a.item("sto_1"); it.Paused == nil || it.Paused.Reason != "no paper" {
		t.Errorf("what was refused changed the hold: %+v", it.Paused)
	}
	asks("bo", "act_off", cloud.ActUnhold, "there is paper")
	is("act_off", engine.OpUnpaused, "there is paper", false)
	asks("bo", "act_again", cloud.ActHold, "no ink")
	is("act_again", engine.OpPaused, "no ink", true)
	asks("bo", "act_bare", cloud.ActUnhold, "")
	is("act_bare", engine.OpUnpaused, "", false)
}

func TestAMessageWrittenOnThePageIsRecordedAsThePersonOnce(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.serve()
	must(t, d.a.Book.Create("sto_1", engine.Created{Title: "a wish", Origin: eve}, ann))
	must(t, d.a.Book.Create("sto_2", engine.Created{Title: "our own"}, ann))
	act := cloud.Act{ID: "act_word", What: cloud.ActMessage, About: "sto_1", Reason: "Which lamp?"}
	d.send("bo", act)
	e := d.settled("act_word")
	act.By = "bo"
	must(t, d.a.obey(t.Context(), []cloud.Act{act}))
	it, err := d.a.item("sto_1")
	must(t, err)
	if len(it.Messages) != 1 {
		t.Fatalf("%d messages were written", len(it.Messages))
	}
	if m := it.Messages[0]; m.ID != e.Sequence || m.From != "bo" || m.To != "eve" || m.Text != "Which lamp?" || m.State != engine.MessageWaits {
		t.Errorf("the message is %+v", m)
	}
	if e.Actor != "bo" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || e.Operation != engine.OpMessageWritten {
		t.Errorf("the event is %+v", e)
	}
	d.send("bo", cloud.Act{ID: "act_own", What: cloud.ActMessage, About: "sto_2", Reason: "Hello?"})
	d.refused("act_own", "sto_2 names nobody outside to answer")
	client, _ := d.client()
	client(cloud.Act{ID: "act_client", What: cloud.ActMessage, About: "sto_1", Reason: "Hello?"})
	d.refused("act_client", "is written by a person of the factory or the orchestrator")
}

func TestThePrimeRefusesAnActFromTheWebWithTheRightThatIsMissing(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	w.edit(configFile, people, `[roles]
reader = []
editor = []
admin = ["ask", "follow", "see", "change", "answer", "manage"]
developer = ["ask", "follow", "see", "change"]
user = ["ask", "follow"]
[people]
ann = ["reader", "editor", "admin"]
bo = ["developer"]
cy = ["user"]
`)
	git(t, w.Root, "commit", "--quiet", "-am", "Roles")
	w.apply()
	w.story("sto_1", "")
	it, err := w.item("sto_1")
	must(t, err)
	action, err := w.Book.Ask("sto_1", engine.Call{Kind: engine.CallDo, Title: "Sign it", Reason: "It is a contract.", Steps: []string{"Sign"}}, engine.Client("Claude for ann", "ann"))
	must(t, err)
	made := func(a cloud.Act) (e ledger.Event, said struct{ Reason, ByRole string }) {
		t.Helper()
		a.About = "sto_1"
		must(t, w.obey(t.Context(), []cloud.Act{a}))
		events, err := w.Log("")
		must(t, err)
		e = events[len(events)-1]
		must(t, json.Unmarshal([]byte(e.Evidence), &said))
		if e.Session != a.ID || e.Actor != a.By || e.Subject != "sto_1" {
			t.Errorf("the event of %s is %+v", a.ID, e)
		}
		return e, said
	}
	move := func(id, by, person string) cloud.Act {
		return cloud.Act{ID: id, By: by, Person: person, What: cloud.ActMove, To: "aside", For: it.EnteredBy}
	}
	for _, c := range []struct {
		act   cloud.Act
		right string
	}{
		{move("act_user", "cy", ""), "change"},
		{move("act_client", "Claude for cy", "cy"), "change"},
		{cloud.Act{ID: "act_raise", By: "cy", What: cloud.ActRaise, To: "sto_2", For: 1}, "change"},
		{cloud.Act{ID: "act_reply", By: "bo", What: cloud.ActReply, For: action, Answer: engine.ReplyDone}, "answer"},
		{cloud.Act{ID: "act_set", By: "bo", What: cloud.ActSetting, Reason: "why", Settings: []cloud.Setting{{Key: engine.RunningMax, To: "2"}}}, "answer"},
	} {
		if e, said := made(c.act); e.Operation != cloud.OpRefused || !strings.Contains(said.Reason, "this needs the right "+c.right) || said.ByRole != "" {
			t.Errorf("%s: %s %s, and not a refusal with the right %s", c.act.ID, e.Operation, e.Evidence, c.right)
		}
	}
	if now, _ := w.item("sto_1"); now.EnteredBy != it.EnteredBy || now.Call == nil {
		t.Errorf("a refused act changed the story: %+v", now)
	}
	if e, said := made(move("act_stop", "bo", "")); e.Operation != engine.OpMoved || said.ByRole != "developer" {
		t.Errorf("a developer moves it: %s %s", e.Operation, e.Evidence)
	}
}

func TestThePrimeRecordsAnAlertOnceAsItsService(t *testing.T) {
	const secret = "s3cret-value-1234"
	w := newLetters(t)
	w.edit("satelle.toml", people, "[roles]\nreader = []\neditor = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\n"+people)
	git(t, w.Root, "commit", "--quiet", "-am", "Describe the roles")
	w.apply()
	alert := func(id, fresh string) cloud.Act {
		return cloud.Act{ID: id, By: "monitor", What: cloud.ActAlert, About: "sto_1", Alert: &cloud.Alert{Kind: cloud.KindAlert, Mark: "disk " + secret, Fresh: fresh, Count: 1},
			Story: &cloud.Story{Title: "Full " + secret, Text: "with " + secret, Link: "https://watch.example/" + secret}}
	}
	sends := func(acts ...cloud.Act) ledger.Event {
		t.Helper()
		must(t, w.obey(t.Context(), acts))
		events, err := w.store.Read(0)
		must(t, err)
		return events[len(events)-1]
	}
	t.Setenv("TRIAL_TOKEN", secret)
	sends(cloud.Act{ID: "act_joins", By: "ann", What: cloud.ActMember, About: "monitor", To: staff.Joined, At: "editor", Maker: "ann", Service: true})
	w.Book.View(func(applied engine.Applied, _ engine.State) {
		monitor, _ := applied.Person("monitor")
		if !slices.Contains(applied.Members, staff.Member{Name: "monitor", Role: "editor", Service: true}) || applied.May(monitor, engine.RightChange) == nil || applied.May(monitor, engine.RightAsk) != nil {
			t.Errorf("the members are %+v", applied.Members)
		}
	})
	if e := sends(alert("act_early", "sto_1")); e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "names no workflow for requests") {
		t.Errorf("a factory that takes no requests writes %+v", e)
	}
	w.edit("workflows/rules.toml", "[workflows]", "[requests]\nworkflow = \"letters\"\n[workflows]")
	git(t, w.Root, "commit", "--quiet", "-am", "Take requests")
	w.apply()
	one, two := alert("act_one", "sto_1"), alert("act_two", "sto_2")
	if e := sends(one, one, two, two); e.Session != "act_two" || e.Operation != engine.OpAlertAdded || e.Subject != "sto_1" || e.Actor != "monitor" || e.Host != cloud.Web {
		t.Errorf("the last event is %+v", e)
	}
	if it, err := w.item("sto_1"); err != nil || it.Alerts.Count != 2 || it.Origin.Source != "monitor" {
		t.Errorf("the request is %+v %v", it, err)
	}
	question := alert("act_question", "sto_3")
	question.About, question.Alert.Kind, question.Alert.Count = "sto_3", cloud.KindQuestion, 0
	if e := sends(question); e.Operation != engine.OpCreated || e.Subject != "sto_3" {
		t.Errorf("a question is recorded as %+v", e)
	}
	for id, is := range map[string]bool{"sto_1": false, "sto_3": true} {
		if it, err := w.item(id); err != nil || it.Alerts.Question != is {
			t.Errorf("that %s is a question is kept as %v, and not as %v: %v", id, !is, is, err)
		}
	}
	events, err := w.store.Read(0)
	must(t, err)
	if slices.ContainsFunc(events, func(e ledger.Event) bool { return strings.Contains(e.Evidence, secret) }) {
		t.Error("the ledger holds the secret")
	}
}

func TestThePrimeRecordsTheAlertOfAServiceInAFactoryWithoutRoles(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	w.edit("workflows/rules.toml", "[workflows]", "[requests]\nworkflow = \"letters\"\n[workflows]")
	git(t, w.Root, "commit", "--quiet", "-am", "Take requests")
	w.apply()
	must(t, w.obey(t.Context(), []cloud.Act{
		{ID: "act_joins", By: "ann", What: cloud.ActMember, About: "monitor", To: staff.Joined, Maker: "ann", Service: true},
		{ID: "act_alert", By: "monitor", What: cloud.ActAlert, About: "sto_1", Alert: &cloud.Alert{Kind: cloud.KindAlert, Mark: "disk", Fresh: "sto_1", Count: 1}, Story: &cloud.Story{Title: "The disk is full", Text: "95 %"}},
	}))
	before, err := w.item("sto_1")
	must(t, err)
	if before.Origin.Source != "monitor" || before.Raised.By != "monitor" || before.Alerts.Count != 1 {
		t.Errorf("the request is %+v", before)
	}
	must(t, w.obey(t.Context(), []cloud.Act{{ID: "act_move", By: "monitor", What: cloud.ActMove, About: "sto_1", For: before.EnteredBy, To: "aside"}}))
	events, err := w.store.Read(0)
	must(t, err)
	if e := events[len(events)-1]; e.Session != "act_move" || e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "this needs the right change, and monitor is a service") {
		t.Errorf("a move by a service is recorded as %+v", e)
	}
	if after, err := w.item("sto_1"); err != nil || after.Step != before.Step {
		t.Errorf("after the refused move the request is at %s, and was at %s: %v", after.Step, before.Step, err)
	}
}

func TestAMessageToTheOrchestratorFromThePageIsRecordedAsThePersonOnce(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	d.a.serve()
	must(t, d.a.Book.Create("sto_1", engine.Created{Title: "our own", Repository: "child"}, ann))
	act := cloud.Act{ID: "act_tell", What: cloud.ActTell, About: "sto_1", Reason: "Cancel it", Attachments: []ledger.Attachment{attachmentOf("why.png", "a door")}}
	d.send("bo", act)
	e := d.settled("act_tell")
	act.By = "bo"
	must(t, d.a.obey(t.Context(), []cloud.Act{act}))
	it, err := d.a.item("sto_1")
	must(t, err)
	if len(it.Wishes) != 1 || it.Wishes[0].ID != e.Sequence || it.Wishes[0].From != "bo" || it.Wishes[0].Text != "Cancel it" || it.Wishes[0].State != engine.WishOpen || len(it.Messages) != 0 {
		t.Errorf("the story holds %+v and %+v", it.Wishes, it.Messages)
	}
	if len(it.Attached) != 1 || it.Attached[0].Attachment != act.Attachments[0] || it.Attached[0].Event != e.Sequence || it.Attached[0].By != "bo" {
		t.Errorf("the story holds the attachments %+v", it.Attached)
	}
	if e.Actor != "bo" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || e.Operation != engine.OpWishTold || e.Subject != "sto_1" {
		t.Errorf("the event is %+v", e)
	}
	d.send("bo", cloud.Act{ID: "act_none", What: cloud.ActTell, About: "sto_none", Reason: "Cancel it"})
	d.refused("act_none", "there is no item sto_none")
}

func newGoverned(t *testing.T, more ...string) *trial {
	t.Helper()
	w := newSmall(t)
	at := filepath.Join(w.Root, folder, "workflows")
	write(t, filepath.Join(at, "custom.toml"), "name = \"custom\"\nstart = \"said\"\n[steps.said]\n[steps.ruled]\ncommand = \"small\"\npass = \"kept\"\n[steps.kept]\nend = true\n[[route]]\nfrom = [\"said\"]\nto = \"ruled\"\n")
	write(t, filepath.Join(at, "wish.toml"), "name = \"wish\"\nstart = \"heard\"\n[steps.heard]\ncommand = \"small\"\npass = \"granted\"\n[steps.granted]\nend = true\n[steps.denied]\nend = true\n")
	write(t, filepath.Join(at, "rules.toml"), "[workflows]\ndefault = \"small\"\n[[workflows.rule]]\ncategory = \"rules\"\nworkflow = \"custom\"\n[requests]\nworkflow = \"wish\"\ntaken = \"granted\"\ndeclined = \"denied\"\n")
	w.config(`[roles]
owner = ["ask", "follow", "see", "change", "answer", "manage"]
developer = ["ask", "follow", "see", "change", "answer"]
[people]
ann = ["owner"]
bo = ["developer"]
[apply]
workflow = "custom"
by = ["owner"]
manage = true
` + strings.Join(more, ""))
	_, err := w.Apply(t.Context(), Caller{Actor: ann}, asFirst)
	must(t, err)
	return w
}

func TestThePrimeCarriesOutATakeAndRefusesALeadWithoutManage(t *testing.T) {
	t.Parallel()
	w := newGoverned(t)
	must(t, w.Book.Create("sto_rule", engine.Created{Title: "a rule", Category: "rules"}, ann))
	it, err := w.item("sto_rule")
	must(t, err)
	made := func(a cloud.Act) (e ledger.Event, reason string) {
		t.Helper()
		before, err := w.Log("")
		must(t, err)
		must(t, w.obey(t.Context(), []cloud.Act{a}))
		events, err := w.Log("")
		must(t, err)
		e = events[len(events)-1]
		if len(events) != len(before)+1 || e.Session != a.ID {
			t.Fatalf("%s makes %d events, the last of them %+v", a.ID, len(events)-len(before), e)
		}
		var said struct{ Reason string }
		must(t, json.Unmarshal([]byte(e.Evidence), &said))
		return e, said.Reason
	}
	wish := func(id, text string) string {
		t.Helper()
		e, reason := made(cloud.Act{ID: id, By: "Claude for bo", Person: "bo", What: cloud.ActRequest, Process: true, Story: &cloud.Story{Text: text}})
		if it, err := w.item(e.Subject); err != nil || !it.Process || it.Raised.For != "bo" {
			t.Fatalf("the request is %+v %v %s", it, err, reason)
		}
		return e.Subject
	}
	one, two, three := wish("act_one", "one gate less"), wish("act_two", "a softer pen"), wish("act_three", "no more ink")

	words := &cloud.Story{Title: "another rule", Category: "rules"}
	const lead = "are for those with the right manage"
	for _, c := range []struct {
		act  cloud.Act
		want string
	}{
		{cloud.Act{ID: "act_move", By: "bo", What: cloud.ActMove, About: "sto_rule", To: "ruled", For: it.EnteredBy}, lead},
		{cloud.Act{ID: "act_new", By: "bo", What: cloud.ActNew, Story: words}, lead},
		{cloud.Act{ID: "act_change", By: "bo", What: cloud.ActChange, About: "sto_rule", For: it.Said(), Story: words}, lead},
		{cloud.Act{ID: "act_client", By: "Claude for ann", Person: "ann", What: cloud.ActNew, Story: words}, lead},
		{cloud.Act{ID: "act_take", By: "bo", What: cloud.ActTake, About: cloud.AboutProcess, Items: []string{one}, Reason: "mine"}, "the right manage"},
		{cloud.Act{ID: "act_decline", By: "bo", What: cloud.ActDecline, About: one, Reason: "no"}, "the right manage"},
		{cloud.Act{ID: "act_client_take", By: "Claude for ann", Person: "ann", What: cloud.ActTake, About: cloud.AboutProcess, Items: []string{one}}, "the right manage"},
	} {
		if e, reason := made(c.act); e.Operation != cloud.OpRefused || !strings.Contains(reason, c.want) {
			t.Errorf("%s: %s %s", c.act.ID, e.Operation, e.Evidence)
		}
	}

	e, _ := made(cloud.Act{ID: "act_both", By: "ann", What: cloud.ActTake, About: cloud.AboutProcess, Items: []string{one, two}, Story: &cloud.Story{Title: "a lighter desk"}, Reason: "good ideas"})
	story, err := w.item(e.Subject)
	must(t, err)
	if story.Workflow != "custom" || story.Title != "a lighter desk" || !slices.Equal(story.From, []string{one, two}) || !strings.Contains(story.Text, one+", asked by bo") {
		t.Errorf("the story is %+v", story)
	}
	if e, _ := made(cloud.Act{ID: "act_no", By: "ann", What: cloud.ActDecline, About: three, Reason: "we need it"}); e.Subject != three || e.Operation != engine.OpMoved {
		t.Errorf("a decline is %+v", e)
	}
	for id, step := range map[string]string{one: "granted", two: "granted", three: "denied"} {
		if it, err := w.item(id); err != nil || it.Step != step || !it.Ended {
			t.Errorf("%s is %+v %v", id, it, err)
		}
	}
	log, err := w.Log(one)
	must(t, err)
	if last := log[len(log)-1]; last.Subject != story.ID || !strings.Contains(last.Evidence, "good ideas") || strings.Contains(last.Evidence, two) {
		t.Errorf("the history of %s ends with %+v", one, last)
	}
}

func TestThePrimeKeepsWhatAMemberWroteInSlackAndWhatBecameOfAnAnswer(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a wish", Origin: engine.Origin{Source: cloud.Slack, Name: "ann"}}, ann))
	does := func(a cloud.Act) (e ledger.Event) {
		t.Helper()
		must(t, w.obey(t.Context(), []cloud.Act{a}))
		events, err := w.Log("")
		must(t, err)
		return events[len(events)-1]
	}
	heard := cloud.Act{ID: "act_heard", By: "bo", What: cloud.ActHeard, About: "sto_1", To: cloud.Slack, At: "C1:7", Reason: "The one in the hall"}
	if e := does(heard); e.Operation != engine.OpMessageReceived || e.Session != "act_heard" || e.Host != cloud.Web {
		t.Errorf("what bo wrote is the event %+v", e)
	}
	written := does(cloud.Act{ID: "act_word", By: "ann", What: cloud.ActMessage, About: "sto_1", Reason: "Thank you"})
	if e := does(cloud.Act{ID: "act_carried", By: ledger.KindSatelle, What: cloud.ActCarried, About: "sto_1", For: written.Sequence, At: "C1:8"}); e.Operation != engine.OpMessageSent || e.ActorKind != ledger.KindSatelle || e.Session != "act_carried" {
		t.Errorf("that the answer is there is the event %+v", e)
	}
	it, err := w.item("sto_1")
	must(t, err)
	if len(it.Messages) != 2 {
		t.Fatalf("the request holds %+v", it.Messages)
	}
	if in, out := it.Messages[0], it.Messages[1]; in.From != "bo" || in.Way != cloud.Slack || in.WayID != "C1:7" || in.Text != "The one in the hall" || out.Way != cloud.Slack || out.State != engine.MessageSent || out.WayID != "C1:8" {
		t.Errorf("the request holds %+v", it.Messages)
	}
	if e := does(cloud.Act{ID: "act_slack", By: "ann", What: cloud.ActSlack, To: "listens", At: "wishes"}); e.Operation != cloud.OpSlack || e.Actor != "ann" || !strings.Contains(e.Evidence, "listens") || !strings.Contains(e.Evidence, "wishes") {
		t.Errorf("that ann named a channel is the event %+v", e)
	}
	heard.ID, heard.By, heard.At = "act_stranger", "zed", "C1:9"
	if e := does(heard); e.Operation != cloud.OpRefused {
		t.Errorf("the word of somebody unknown is the event %+v", e)
	}
}

func TestThePrimeWritesWhoRemovedWhichMachineAndWhen(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	at := time.Date(2026, 12, 26, 1, 2, 3, 0, time.UTC)
	removal := cloud.Act{ID: "act_gone", By: "zed", What: cloud.ActMachine, At: "attic (host 5)", Made: at}
	for range 2 {
		must(t, w.obey(t.Context(), []cloud.Act{removal}))
	}
	events, err := w.Log("")
	must(t, err)
	events = slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Session != removal.ID })
	if len(events) != 1 {
		t.Fatalf("the act that came twice is recorded as %+v", events)
	}
	var said engine.Removal
	must(t, json.Unmarshal([]byte(events[0].Evidence), &said))
	if e := events[0]; e.Operation != engine.OpRemoved || e.Actor != "zed" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || said != (engine.Removal{Worker: "host 5", Host: "attic (host 5)", At: at}) {
		t.Errorf("the removal is the event %+v", e)
	}
}

func TestThePrimeWritesWhichKeyWasMadeWithNobodyConfirmingIt(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	at := time.Date(2026, 12, 28, 1, 2, 3, 0, time.UTC)
	made := cloud.Act{ID: "act_key", By: "zed", What: cloud.ActKey, Key: &cloud.Key{Name: "remotes", Machine: "attic", Made: at}}
	allowed := cloud.Act{ID: "act_on", By: "ann", What: cloud.ActKey, To: "allowed", At: "keys for work without a confirmation"}
	for range 2 {
		must(t, w.obey(t.Context(), []cloud.Act{made, allowed}))
	}
	events, err := w.Log("")
	must(t, err)
	events = slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Session != made.ID && e.Session != allowed.ID })
	if len(events) != 2 {
		t.Fatalf("two acts that came twice are recorded as %+v", events)
	}
	for i, want := range [][]string{{"zed", "remotes", "made 2026-12-28 01:02:03 UTC by the machine attic, and nobody confirmed it"}, {"ann", "allowed", "keys for work without a confirmation"}} {
		if e := events[i]; e.Operation != cloud.OpKey || e.Actor != want[0] || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || !strings.Contains(e.Evidence, want[1]) || !strings.Contains(e.Evidence, want[2]) {
			t.Errorf("the event is %+v, and not of %q", e, want)
		}
	}
}

func TestThePrimeWritesWhoChangedTheConnectionToGitHub(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	does := func(by string) (e ledger.Event) {
		t.Helper()
		must(t, w.obey(t.Context(), []cloud.Act{{ID: "act_" + by, By: by, What: cloud.ActGitHub, To: "added", At: "acme/house"}}))
		events, err := w.Log("")
		must(t, err)
		return events[len(events)-1]
	}
	if e := does("ann"); e.Operation != cloud.OpGitHub || e.Actor != "ann" || e.Host != cloud.Web || !strings.Contains(e.Evidence, "added") || !strings.Contains(e.Evidence, "acme/house") {
		t.Errorf("that ann added a repository is the event %+v", e)
	}
	if e := does("zed"); e.Operation != cloud.OpRefused {
		t.Errorf("the change of somebody without the right is the event %+v", e)
	}
}

func TestThePrimeRaisesAnIssueAsSatelleAndOnceWithWhatAScriptPassedOn(t *testing.T) {
	t.Parallel()
	w := newLetterbox(t, "[roles]\nreader = []\nkeeper = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\n[people]\nann = [\"reader\", \"keeper\"]\n")
	issue := func(id, number string) cloud.Act {
		return cloud.Act{ID: id, By: ledger.KindSatelle, What: cloud.ActIssue, Story: &cloud.Story{Title: "A leak", Text: "It rains in.", Source: "github", SourceName: "octo", Link: "https://github.example/issues/" + number}}
	}
	must(t, w.obey(t.Context(), []cloud.Act{issue("act_one", "1"), issue("act_one", "1")}))
	e := w.last()
	it, err := w.item(e.Subject)
	must(t, err)
	if e.Session != "act_one" || e.Operation != engine.OpCreated || e.ActorKind != ledger.KindSatelle || it.Raised.For != "" || it.Workflow != "letters" || it.Title != "A leak" || it.Text != "It rains in." ||
		it.Origin != (engine.Origin{Source: "github", Name: "octo", Link: "https://github.example/issues/1"}) {
		t.Errorf("the issue is %+v and the request %+v", e, it)
	}
	_, _, err = w.Book.Request("sto_script", engine.Created{Title: "Passed on", Text: "By a script.", Origin: engine.Origin{Source: "github", Link: "https://github.example/issues/2"}}, ann)
	must(t, err)
	must(t, w.obey(t.Context(), []cloud.Act{issue("act_two", "2")}))
	if e := w.last(); e.Session != "act_two" || e.Operation != cloud.OpAskedAgain || e.Subject != "sto_script" {
		t.Errorf("an issue that a script passed on before is settled by %+v", e)
	}
	events, err := w.store.Read(0)
	must(t, err)
	if n := created(events); n != 2 {
		t.Errorf("two issues are %d requests", n)
	}
}

func TestAnAnswerFromTheWebThatCameSecondIsToldWhoWasFirst(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	w.edit("workflows/letters.toml", "person = \"reader\"\n", "person = \"reader\"\norchestrator = true\nquestion = \"Is it liked?\"\nyes = \"It is sent.\"\nno = \"It is put aside.\"\n")
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Trust")
	w.apply()
	w.story("sto_1", "child")
	w.recorded("sto_1")
	w.begin("sto_1", "")
	it, err := w.item("sto_1")
	must(t, err)
	asked := it.Open["liked#0"].Event()
	must(t, w.Book.Reply(asked, engine.ReplyYes, "it is kind", engine.Actor{Name: "claude", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}))
	must(t, w.obey(t.Context(), []cloud.Act{{ID: "act_no", By: "ann", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.No, Reason: "I do not like it"}}))
	events, err := w.store.Read(0)
	must(t, err)
	var said notDone
	must(t, json.Unmarshal([]byte(events[len(events)-1].Evidence), &said))
	if !strings.HasSuffix(said.Reason, "is closed: claude as orchestrator answered it first, with yes") || events[len(events)-1].Operation != cloud.OpRefused {
		t.Errorf("the late answer is told %+v", said)
	}
}

func TestThePageStatusHasTheSameNumbersOfItemsAsSatelleStatus(t *testing.T) {
	testutil.OnTheRealClock(t, "the server of the pages keeps or gives it, in Postgres")
	d := newDesk(t)
	lead := engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		d.a.raise(id)
		must(t, d.a.Book.Pause(id, "", time.Now().Add(time.Hour), "no paper", lead))
	}
	must(t, d.a.Book.Unpause("sto_2", "there is paper", lead))
	must(t, d.a.Book.Pause("sto_2", "", time.Time{}, "no ink", lead))
	d.a.serve()
	s, err := d.a.Status(t.Context())
	must(t, err)
	p := s.Progress
	if p.Open != 3 || p.Nothing != 1 || p.Longest == nil || p.Longest.ID != "sto_1" {
		t.Fatalf("satelle status has %+v", p)
	}
	want := []string{fmt.Sprint(p.Open), p.Longest.ID, p.Longest.Since.UTC().Format("2006-01-02T15:04:05Z"), fmt.Sprint(p.Nothing)}
	b, form := d.SignIn(d.a.server, cloudtest.Ann), regexp.MustCompile(`(?s)<dt>Not ended</dt><dd>(\d+)</dd>.*?/stories/([^"]+)">.*?datetime="([^"]+)".*?<dt>Nothing moves</dt><dd[^>]*><a [^>]*>(\d+)</a>`)
	var body string
	d.a.until("the page has the numbers of satelle status", func() bool {
		body = b.Open(d.a.server + "/f/trial/status").Body
		m := form.FindStringSubmatch(body)
		return m != nil && slices.Equal(m[1:], want)
	})
}
