package cloudtest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	grownFactory  = "trial"
	grownEnded    = 1_800
	grownOpen     = 200
	grownMachines = 12

	bytesOfAnAnswer = 800
)

var (
	patron   = engine.Actor{Name: Ann.Principal, Kind: ledger.KindPerson, Roles: []string{"patron"}}
	itself   = engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	grownSet = engine.Set{
		Workflows: map[string]engine.Workflow{"essay": {Name: "essay", Start: "prose", Steps: map[string]engine.Step{
			"prose": {Agent: "scribe", Skill: "write", Gates: [][]string{{"critic"}}, Pass: "shelf", Fail: "prose"},
			"shelf": {End: true},
		}}},
		Gates:        map[string]engine.Gate{"critic": {Review: "criticism", Agents: []string{"grumbler"}}},
		Rules:        engine.Rules{Default: "essay"},
		Roles:        map[string][]string{"patron": staff.Rights()},
		People:       map[string][]string{Ann.Principal: {"patron"}},
		Repositories: []string{grownFactory},
	}
)

type written []ledger.Event

func (w *written) Read(after uint64) ([]ledger.Event, error) { return (*w)[after:], nil }

func (w *written) Append(events []ledger.Event) error {
	*w = append(*w, events...)
	return nil
}

func sound(err error) {
	if err != nil {
		panic(err)
	}
}

func sized(words string, size int) string { return strings.Repeat(words, size/len(words)+1)[:size] }

func lived(rounds, described, text int, runs bool) (life written) {
	book, err := engine.Open(&life, "nut", time.Now)
	sound(err)
	_, err = book.Apply(&grownSet, patron)
	sound(err)
	sound(book.Create("sto_1", engine.Created{Title: "The title of a story, which is as long as titles are", Text: sized("The text of a story. ", text),
		Repository: grownFactory, Revision: engine.Revision{ID: "rev"}}, patron))
	next := func() engine.Action {
		due, err := book.Due()
		sound(err)
		sound(book.Do(due[0], itself, "nut"))
		return due[0]
	}
	answers := func(v engine.Verdict) {
		r := next().Answer(v, sized("What an agent said. ", bytesOfAnAnswer))
		r.Session, r.Family = "ses-"+r.Gate, "bards"
		sound(book.Finish(r, itself))
	}
	for n := range rounds {
		answers(engine.Passed)
		if n == rounds-1 && described == 0 {
			answers(engine.Passed)
		} else {
			answers(engine.Failed)
		}
		next()
	}
	for n := range described {
		sound(book.Describe("sto_1", "verse", []string{fmt.Sprintf("mood:%d", n)}, patron))
	}
	if runs {
		next()
	}
	return life
}

var grown = sync.OnceValue(func() []ledger.Event {
	const day = 24 * time.Hour
	ended, open, running, now := lived(11, 0, 1_500, false), lived(7, 4, 13_000, false), lived(7, 4, 13_000, true), time.Now()
	at := func(e ledger.Event, before time.Duration) ledger.Event {
		e.At = now.Add(-before).UTC().Format(time.RFC3339Nano)
		return e
	}
	events := make([]ledger.Event, 0, grownEnded*len(ended)+grownOpen*len(running))
	events = ledger.Append(events, at(open[0], 100*day))
	live := func(id string, life written, from, to time.Duration) {
		for i, e := range life[1:] {
			e.Subject = id
			events = ledger.Append(events, at(e, from-(from-to)*time.Duration(i)/time.Duration(len(life))))
		}
	}
	for i := range grownEnded {
		each := 90 * day / grownEnded
		from := 95*day - time.Duration(i)*each
		live(fmt.Sprintf("sto_e%07x", i), ended, from, from-each)
	}
	for i := range grownOpen {
		each := 12 * time.Hour / grownOpen
		from := 13*time.Hour - time.Duration(i)*each
		life := open
		if i%10 == 0 {
			life = running
		}
		live(fmt.Sprintf("sto_%08x", i), life, from, from-each)
	}
	return events
})

func Grown() []ledger.Event { return slices.Clip(grown()) }

func Large(t testing.TB) Database {
	t.Helper()
	s := On(t, Empty(t))
	s.Still = true
	s.SignIn(s.StartServer(Ann, "https://hub.example").URL, Ann)
	Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, '"+grownFactory+"' FROM cloud.accounts",
		fmt.Sprintf(`WITH made AS (INSERT INTO cloud.credentials (hash, account, machine, signed) SELECT convert_to('nut-' || n, 'UTF8'), f.account, 'nut-' || n, 'person'
			FROM cloud.factories f, generate_series(0, %d) n RETURNING id)
			INSERT INTO cloud.hosts (factory, host, seen, serves, offer) SELECT f.id, made.id, clock_timestamp() + interval '1 hour', clock_timestamp() + interval '1 hour', '{"items":1}' FROM made, cloud.factories f`, grownMachines-1))
	conn := Connect(t, s.Owner)
	defer conn.Close(context.Background())
	var id int64
	must(t, conn.QueryRow(context.Background(), "SELECT id FROM cloud.factories").Scan(&id))
	Hold(t, s.Server, id, Grown())
	s.Settle()
	return s.Database
}

func Change(t testing.TB, address, id, tag string) {
	t.Helper()
	conn := Connect(t, address)
	defer conn.Close(context.Background())
	var factory int64
	var text string
	must(t, conn.QueryRow(context.Background(), "SELECT factory, event FROM cloud.events ORDER BY sequence DESC LIMIT 1").Scan(&factory, &text))
	var last ledger.Event
	must(t, json.Unmarshal([]byte(text), &last))
	evidence, err := json.Marshal(engine.Created{Category: "verse", Tags: []string{tag}})
	must(t, err)
	Hold(t, address, factory, ledger.Append([]ledger.Event{last}, ledger.Event{At: time.Now().UTC().Format(time.RFC3339Nano), Actor: patron.Name, ActorKind: patron.Kind,
		Host: "nut", Operation: engine.OpDescribed, Subject: id, Station: "prose", Evidence: string(evidence)})[1:])
}
