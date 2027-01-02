package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *trial) withoutLedger(do func()) {
	w.t.Helper()
	aside := w.t.TempDir()
	move := func(from, to string) {
		for _, name := range []string{"ledger.db", stateFile} {
			for _, end := range []string{"", "-wal", "-shm"} {
				if err := os.Rename(filepath.Join(from, name+end), filepath.Join(to, name+end)); !errors.Is(err, os.ErrNotExist) {
					must(w.t, err)
				}
			}
		}
	}
	move(w.runtime(), aside)
	defer move(aside, w.runtime())
	do()
	if exists(w.runtime("ledger.db")) {
		w.t.Error("a ledger was made")
	}
}

func (w *trial) answersTo(question string) (string, error) {
	w.t.Helper()
	q, err := query.Read([]byte(question))
	must(w.t, err)
	var said []byte
	err = Query(w.t.Context(), w.Root, &Opener{Form: "mine"}, q, Going{}, func(text []byte) error {
		said = append(said, text...)
		return nil
	})
	var line map[string]any
	if err != nil {
		return "", err
	}
	must(w.t, json.Unmarshal(said, &line))
	delete(line["last"].(map[string]any), "at")
	data, err := json.MarshalIndent(line, "", " ")
	must(w.t, err)
	return string(data), nil
}

func (w *trial) answersAlike(question string, holds ...string) {
	w.t.Helper()
	with, err := w.answersTo(question)
	must(w.t, err)
	for _, one := range holds {
		if !strings.Contains(with, one) {
			w.t.Errorf("%s is answered without %q:\n%s", question, one, with)
		}
	}
	w.withoutLedger(func() {
		without, err := w.answersTo(question)
		if err != nil || without != with {
			w.t.Errorf("%s is answered in another way without the ledger (%v):\n%s", question, err, differs(with, without))
		}
	})
}

func differs(with, without string) string {
	one, other := strings.Split(with, "\n"), strings.Split(without, "\n")
	at := 0
	for at < min(len(one), len(other)) && one[at] == other[at] {
		at++
	}
	near := func(lines []string) string { return strings.Join(lines[max(0, at-5):min(at+5, len(lines))], "\n") }
	return fmt.Sprintf("with it, of %d lines\n%.3000s\nwithout it, of %d lines\n%.3000s", len(one), near(one), len(other), near(other))
}

func TestAMachineWithoutTheLedgerAnswersEachPartOfAQuestionAsOneWithIt(t *testing.T) {
	t.Parallel()
	a, b, stage := sharedTrial(t, "limit = 1\n")
	for _, id := range []string{"sto_aside", "sto_1", "sto_2", "sto_3", "sto_4", "sto_5"} {
		write(t, filepath.Join(stage, "open-"+id), "")
	}
	long := strings.Repeat("ä long text ", 200_000)
	must(t, a.Book.Create("sto_long", engine.Created{Title: "Long", Text: long, Repository: "child"}, ann))
	must(t, a.Book.Note(engine.OpRemoved, "", map[string]string{"Worker": "nut (host 9)", "Name": "nut"}, satelle))
	for i := range 700 {
		must(t, a.Book.Note("host.told", "sto_long", map[string]int{"N": i}, satelle))
	}
	must(t, a.send(t.Context()))
	_, err := b.Join(t.Context(), b.server, "")
	must(t, err)
	for _, name := range query.Names() {
		choice := map[string]string{"work": `{"where":{"id":["sto_long","sto_1","sto_none"]}}`}[name]
		if choice == "" {
			choice = "{}"
		}
		b.answersAlike(`{"version":1,"parts":{"`+name+`":`+choice+`}}`, map[string]string{
			"stories": "Title of sto_over", "actions": "it costs money", "messages": "Was it worth it?", "work": long[:1000], "machines": hostname(), "events": "host.told"}[name])
	}
	for question, holds := range map[string]string{
		`"stories":{"where":{"ended":true},"give":["title"]},"machines":{"give":["name"]}`:     "sto_over",
		`"stories":{"order":["-raised","id"],"most":3}`:                                        "sto_long",
		`"messages":{"where":{"item":["sto_over","sto_held"]}}`:                                "Hello",
		`"events":{"order":["-id"],"most":620}`:                                                "host.told",
		`"events":{"where":{"item":"sto_1"},"give":["did","item","machine"]}`:                  "sto_1",
		`"events":{"where":{"id":[3,1,99999]}}`:                                                "",
		`"events":{"where":{"id":{"min":2,"max":9}},"order":["actor"],"most":2}`:               "",
		`"actions":{"where":{"kind":"decide"}},"runs":{},"releases":{"where":{"ended":false}}`: "Which",
	} {
		b.answersAlike(`{"version":1,"parts":{`+question+`}}`, holds)
	}
}

func TestAPersonWhoReadsOnlyTheirOwnReadsNoMoreWithoutTheLedger(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	me, err := Username()
	must(t, err)
	w.edit(configFile, "[machine]\n", "[machine]\n[roles]\nuser = [\"ask\", \"follow\"]\nadmin = [\"ask\", \"see\", \"manage\"]\n[people]\nann = [\"admin\"]\n"+me+" = [\"user\"]\n")
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Roles")
	w.apply()
	mine := engine.Actor{Name: me, Kind: ledger.KindPerson}
	must(t, w.Book.Create("sto_theirs", engine.Created{Title: "Theirs", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_mine", engine.Created{Title: "Mine", Repository: "child"}, mine))
	a := s.member(w, false)
	_, err = a.Join(t.Context(), a.server, "")
	must(t, err)
	must(t, a.send(t.Context()))
	for _, part := range []string{"stories", "events", "runs", "messages", "actions", "releases"} {
		a.answersAlike(`{"version":1,"parts":{"` + part + `":{}}}`)
	}
	with, err := a.answersTo(`{"version":1,"parts":{"stories":{"most":1}}}`)
	must(t, err)
	if !strings.Contains(with, "Mine") || strings.Contains(with, "Theirs") {
		t.Errorf("the stories are %s", with)
	}
	a.answersAlike(`{"version":1,"parts":{"stories":{"most":1}}}`)
	f, err := Pull(t.Context(), a.Root, nil)
	must(t, err)
	defer f.Close()
	_, _, err = f.Listed()
	must(t, err)
	reads, err := f.Reader()
	must(t, err)
	if reads("sto_mine") != nil || reads("sto_theirs") == nil {
		t.Errorf("it reads its own with %v and that of another with %v", reads("sto_mine"), reads("sto_theirs"))
	}
}

func statusSaid(t *testing.T, f *Factory, err error) map[string]any {
	t.Helper()
	must(t, err)
	defer f.Close()
	now, err := f.Status(t.Context())
	must(t, err)
	data, err := json.Marshal(now)
	must(t, err)
	said := map[string]any{}
	must(t, json.Unmarshal(data, &said))
	joined := said["Joined"].(map[string]any)
	return map[string]any{"factory": withoutBeats(map[string]any{"joined": joined}), "rest": said}
}

func TestAMachineWithoutTheLedgerSaysOfTheFactoryWhatStatusSays(t *testing.T) {
	t.Parallel()
	a, b, stage := sharedTrial(t, "limit = 1\n")
	alike := func(when string, says ...string) {
		t.Helper()
		var with, without map[string]any
		defer func() {
			if t.Failed() {
				for name, value := range with["rest"].(map[string]any) {
					if other := without["rest"].(map[string]any)[name]; !reflect.DeepEqual(value, other) {
						one, _ := json.Marshal(value)
						two, _ := json.Marshal(other)
						t.Logf("%s: %s\n with    %s\n without %s", when, name, one, two)
					}
				}
			}
		}()
		b.until("status says without the ledger what it says with it, "+when, func() bool {
			_, err := b.Join(t.Context(), b.server, "")
			must(t, err)
			f, err := Read(b.Root, &Opener{Form: "mine"})
			with = statusSaid(t, f, err)
			f, err = Pull(t.Context(), b.Root, nil)
			without = statusSaid(t, f, err)
			for _, said := range []map[string]any{with, without} {
				delete(said["rest"].(map[string]any), "Machine")
			}
			said := !slices.ContainsFunc(says, func(name string) bool {
				list, is := with["rest"].(map[string]any)[name].([]any)
				return with["rest"].(map[string]any)[name] == nil || is && len(list) == 0
			})
			return said && reflect.DeepEqual(with, without)
		})
	}
	everywhere := []string{"Items", "Joined", "Actions", "Wishes", "Commit", "Attached", "Exceptions"}
	alike("while no machine serves", everywhere...)
	a.serve()
	a.says("this machine is prime under number")
	alike("while another one leads", append(everywhere, "Runs")...)
	b.answersAlike(`{"version":1,"parts":{"runs":{}}}`, "sto_", `"machine"`)
	for _, id := range []string{"sto_aside", "sto_1", "sto_2", "sto_3", "sto_4", "sto_5"} {
		write(t, filepath.Join(stage, "open-"+id), "")
	}
}

type changing struct {
	do   func(part string, said map[string]any)
	cuts func(part string) bool
	sees func(path string, sent, got int)
	old  bool
}

func (c *changing) RoundTrip(r *http.Request) (*http.Response, error) {
	part := ""
	if c.old && r.URL.Path == cloud.QueryPath {
		return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("the hub has nothing here")), Request: r}, nil
	}
	if r.URL.Path == cloud.QueryPath {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		var asked struct{ Parts map[string]any }
		json.Unmarshal(data, &asked)
		for name := range asked.Parts {
			part = name
		}
	}
	sent := max(0, int(r.ContentLength))
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil || part == "" && (c.sees == nil || r.URL.Path == cloud.NoticesPath) {
		return resp, err
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if c.sees != nil {
		c.sees(r.URL.Path, sent, len(data))
	}
	if c.do != nil {
		said := map[string]any{}
		if json.Unmarshal(data, &said) == nil {
			c.do(part, said)
			data, _ = json.Marshal(said)
		}
	}
	if c.cuts != nil && c.cuts(part) {
		data = data[:len(data)/2]
	}
	resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(data)), int64(len(data))
	resp.Header.Del("Content-Length")
	return resp, nil
}

func (m *member) whole(ctx context.Context) map[string]func() error {
	pulled := func(do func(f *Factory) error) func() error {
		return func() error {
			f, err := Pull(ctx, m.Root, []string{"sto_1"})
			if err != nil {
				return err
			}
			defer f.Close()
			return do(f)
		}
	}
	return map[string]func() error{
		"item":   pulled(func(f *Factory) error { return nil }),
		"items":  pulled(func(f *Factory) error { _, _, err := f.Listed(); return err }),
		"status": pulled(func(f *Factory) error { _, err := f.Status(ctx); return err }),
		"record": pulled(func(f *Factory) error { return f.EachEvent(func(ledger.Event) error { return nil }) }),
		"events": pulled(func(f *Factory) error { _, err := f.Log("sto_1"); return err }),
		"stories": func() (err error) {
			m.withoutLedger(func() { _, err = m.answersTo(`{"version":1,"parts":{"stories":{}}}`) })
			return err
		},
	}
}

func TestAnAnswerThatBreaksOffGivesNothingAndNamesWhatIsMissing(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.member(newSmall(t), false)
	m.apply()
	must(t, m.Book.Create("sto_1", engine.Created{Title: "One", Repository: "child"}, ann))
	_, err := m.Join(t.Context(), m.server, "")
	must(t, err)
	must(t, m.send(t.Context()))
	names := map[string]string{"item": "the story sto_1", "items": "the stories of trial", "status": "the status of trial", "record": "the events 1 to ", "events": "the events of sto_1", "stories": "the stories of trial"}
	for part, ask := range m.whole(t.Context()) {
		must(t, ask())
		m.changes.Store(&changing{cuts: func(of string) bool { return of == part }})
		if err := ask(); err == nil || !strings.Contains(err.Error(), "does not hold "+names[part]) {
			t.Errorf("with a broken answer to %s it ends with %v", part, err)
		}
		m.changes.Store(nil)
	}
	m.changes.Store(&changing{do: func(part string, said map[string]any) {
		if part == "record" {
			record := said["parts"].(map[string]any)["record"].(map[string]any)
			record["rows"] = slices.Delete(record["rows"].([]any), 1, 2)
		}
	}})
	if err := m.whole(t.Context())["record"](); err == nil || !strings.Contains(err.Error(), "the answer lacks 2") {
		t.Errorf("without one of its events the log ends with %v", err)
	}
	behind := 2
	m.changes.Store(&changing{do: func(_ string, said map[string]any) {
		if behind--; behind >= 0 {
			said["behind"] = "it is behind"
		}
	}})
	if err := m.whole(t.Context())["item"](); err != nil || behind >= 0 {
		t.Errorf("a server that was behind is not asked again: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.changes.Store(&changing{do: func(_ string, said map[string]any) {
		said["behind"] = "it is behind"
		cancel()
	}})
	if err := m.whole(ctx)["item"](); err == nil || !strings.Contains(err.Error(), "does not hold what is applied in trial") {
		t.Errorf("while the server stays behind it ends with %v", err)
	}
}

func TestAPrimeWithoutItsLedgerChangesNothing(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	m := s.member(newSmall(t), false)
	m.apply()
	must(t, m.Book.Create("sto_1", engine.Created{Title: "One", Repository: "child"}, ann))
	_, err := m.Join(t.Context(), m.server, "")
	must(t, err)
	must(t, m.send(t.Context()))
	m.withoutLedger(func() {
		if _, err := Open(m.Root); !errors.As(err, new(NotWhole)) {
			t.Errorf("it opens with %v", err)
		}
		f, err := Pull(t.Context(), m.Root, []string{"sto_1"})
		must(t, err)
		defer f.Close()
		for _, act := range []string{"story tag", "story new", ExceptionBegin} {
			if err := f.MayChange(t.Context(), act); !errors.As(err, new(NotWhole)) || !strings.Contains(err.Error(), act+" needs the whole ledger of the factory trial") {
				t.Errorf("%s may go on with %v", act, err)
			}
		}
		if _, err := f.findingFromAgent(t.Context(), "sto_1", cloud.Finding{Kind: "unchecked", Text: "it"}, time.Hour); !errors.As(err, new(NotWhole)) {
			t.Errorf("a finding ends with %v", err)
		}
		found := Doctor(t.Context(), m.Root, "", false)
		if i := slices.IndexFunc(found, func(d Finding) bool { return d.What == "ledger" }); i < 0 || !found[i].Works || !strings.Contains(found[i].Note, "satelle join --as lead fetches the whole ledger") {
			t.Errorf("doctor finds %+v", found)
		}
		if slices.ContainsFunc(found, func(d Finding) bool { return d.What == "applied" && !d.Works }) {
			t.Errorf("doctor says that nothing is applied: %+v", found)
		}
	})
}
