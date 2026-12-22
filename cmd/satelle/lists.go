package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func (c call) encode(v any) error {
	e := json.NewEncoder(c.out)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func (c call) table(rows [][]string) {
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	flat := strings.NewReplacer("\n", " ", "\t", " ")
	for _, row := range rows {
		var cells []string
		for _, cell := range row {
			cells = append(cells, flat.Replace(cell))
		}
		fmt.Fprintln(w, "  "+strings.TrimRight(strings.Join(cells, "\t"), "\t"))
	}
	w.Flush()
}

type row struct {
	ID         string
	Title      string
	Workflow   string
	Step       string
	Ended      bool
	Category   string   `json:",omitempty"`
	Tags       []string `json:",omitempty"`
	Repository string   `json:",omitempty"`
	Queue      string   `json:",omitempty"`
	Carries    []string `json:",omitempty"`
}

func rowOf(it engine.Item) row {
	r := row{ID: it.ID, Title: it.Title, Workflow: it.Workflow, Step: it.Step, Ended: it.Ended, Category: it.Category, Tags: it.Tags,
		Repository: it.Repository, Queue: it.Queue}
	for _, carried := range it.Carries {
		r.Carries = append(r.Carries, carried.Item)
	}
	return r
}

func (c call) storyList(f *host.Factory) error {
	rows := []row{}
	var lines [][]string
	for _, it := range f.Items() {
		r := rowOf(it)
		rows = append(rows, r)
		lines = append(lines, []string{r.ID, r.Workflow, r.Step, r.Repository, r.Title + strings.Join(r.Carries, " ")})
	}
	if c.json {
		return c.encode(rows)
	}
	c.table(lines)
	return nil
}

type shown struct {
	row
	Text     string
	Revision string
	Last     string
	Results  map[string]engine.Outcome
	Ledger   []entry
}

func (c call) storyShow(f *host.Factory) error {
	items := f.Items()
	i := slices.IndexFunc(items, func(it engine.Item) bool { return it.ID == c.args[0] })
	if i < 0 {
		return fmt.Errorf("there is no item %s", c.args[0])
	}
	it := items[i]
	events, err := f.Log(it.ID)
	if err != nil {
		return err
	}
	s := shown{rowOf(it), it.Text, it.Revision.ID, it.Last.Reason, it.Results, entries(events)}
	if c.json {
		return c.encode(s)
	}
	c.say("%s  %s", s.ID, s.Title)
	c.table([][]string{{"workflow", s.Workflow}, {"step", s.Step}, {"last move", s.Last}, {"category", s.Category}, {"tags", strings.Join(s.Tags, ", ")},
		{"repository", s.Repository}, {"revision", s.Revision}, {"carries", strings.Join(s.Carries, " ")}})
	if s.Text != "" {
		c.say("\n%s", strings.TrimSpace(s.Text))
	}
	c.say("\ngates")
	var gates [][]string
	for _, name := range slices.Sorted(maps.Keys(s.Results)) {
		r := s.Results[name]
		gates = append(gates, []string{strings.TrimSuffix(name, "#0"), string(r.Verdict), r.Reason + r.Rule})
	}
	c.table(gates)
	c.say("\nledger")
	c.entries(s.Ledger)
	return nil
}

func (c call) status(f *host.Factory) error {
	s, err := f.Status(c.ctx)
	if err != nil {
		return err
	}
	if c.json {
		return c.encode(s)
	}
	serve := "serve runs"
	if !s.Serving {
		serve = "serve is not running"
	}
	c.say("%s: %s, at most %d items at once, applied %.12s", s.Name, serve, s.Items, s.Applied)
	if j := s.Joined; j != nil {
		who := "signed in as " + j.SignedIn + with(j.Key)
		if j.SignedIn == "" {
			who = j.Fault
		}
		c.say("joined to %s as %s: %s, %d events still to be sent", j.Server, j.Name, who, j.Unsent)
		c.hosts(j.Hosts, s.Runs)
	}
	for _, part := range []struct {
		title string
		lines []host.Line
	}{{"needs a person", s.Person}, {"runs", s.Runs}, {"waits", s.Waits}, {"queues", s.Queues}} {
		if len(part.lines) == 0 {
			continue
		}
		c.say("\n%s", part.title)
		var rows [][]string
		for _, l := range part.lines {
			since := ""
			if l.Since != nil {
				since = "for " + time.Since(*l.Since).Round(time.Second).String()
			}
			on := ""
			if l.Host != "" {
				on = "on " + l.Host
			}
			rows = append(rows, []string{l.Item + l.Queue, l.Step, l.What, since, l.Do + on})
		}
		c.table(rows)
	}
	if len(s.Load) != 0 {
		c.say("\nload")
		var rows [][]string
		for _, l := range s.Load {
			rows = append(rows, []string{l.Group, fmt.Sprint(l.Items), l.State})
		}
		c.table(rows)
	}
	return nil
}

func (c call) hosts(hosts []cloud.Host, runs []host.Line) {
	if len(hosts) == 0 {
		return
	}
	c.say("\nhosts")
	var rows [][]string
	for _, h := range hosts {
		role := "stands by"
		if h.Prime {
			role = "prime"
		}
		if h.HandedBack {
			role += ", handed the role back"
		}
		this := ""
		if h.This {
			this = "this host"
		}
		does := []string{}
		for _, l := range runs {
			if l.Host == h.Name() {
				does = append(does, l.Item+" "+l.Step)
			}
		}
		work := "does nothing now"
		if len(does) != 0 {
			work = "does " + strings.Join(does, ", ")
		}
		rows = append(rows, []string{h.Name(), role, "signed in as a " + h.Signed, "seen " + h.Seen.Local().Format("2006-01-02 15:04:05"), work, this})
	}
	c.table(rows)
	if len(hosts) > 1 {
		c.say("the prime hands the work out, and every host that serves does some of it")
	}
}

type entry struct {
	Sequence uint64
	At       string
	Actor    string
	Kind     string
	Did      string
	Item     string `json:",omitempty"`
	Step     string `json:",omitempty"`
	Evidence json.RawMessage
}

func entries(events []ledger.Event) []entry {
	out := []entry{}
	for _, e := range events {
		out = append(out, entry{e.Sequence, e.At, e.Actor, e.ActorKind, strings.TrimPrefix(e.Operation, "engine."), e.Subject, e.Station, json.RawMessage(e.Evidence)})
	}
	return out
}

func (c call) log(f *host.Factory) error {
	id := ""
	if len(c.args) != 0 {
		id = c.args[0]
	}
	events, err := f.Log(id)
	if err != nil {
		return err
	}
	if c.json {
		return c.encode(entries(events))
	}
	c.entries(entries(events))
	return nil
}

func (c call) entries(list []entry) {
	var rows [][]string
	for _, e := range list {
		at, _ := time.Parse(time.RFC3339Nano, e.At)
		var said struct{ Gate, Command, Agent, To, Verdict, Reason string }
		json.Unmarshal(e.Evidence, &said)
		what := []string{e.Did}
		for _, v := range []string{said.Gate, said.Command, said.Agent, said.Verdict} {
			if v != "" {
				what = append(what, v)
			}
		}
		if said.To != "" {
			what = append(what, "to", said.To)
		}
		item := e.Item
		if e.Did == "applied" {
			item = ""
		}
		rows = append(rows, []string{fmt.Sprint(e.Sequence), at.Local().Format("2006-01-02 15:04:05"), e.Actor, item, e.Step, strings.Join(what, " "), said.Reason})
	}
	c.table(rows)
}
