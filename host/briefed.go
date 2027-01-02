package host

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud/offers"
)

const (
	briefFiles = "briefs"
	briefMost  = time.Minute
	briefKept  = 30 * 24 * time.Hour

	ofBrief = "brief-"
	ofAct   = "act-"

	briefsUnread = "that a session here did not get its role is not told: "
)

type briefNote struct {
	Program  string
	Session  string    `json:",omitempty"`
	Began    time.Time `json:",omitzero"`
	Ended    time.Time `json:",omitzero"`
	Acted    time.Time `json:",omitzero"`
	Fault    string    `json:",omitempty"`
	Checkout string
	Hookless bool `json:",omitempty"`

	path    string
	changed time.Time
}

func (n briefNote) ground(now time.Time) (at time.Time) {
	switch {
	case !n.Acted.IsZero():
		return n.Acted
	case n.Ended.Before(n.Began) && (n.Fault != "" || now.Sub(n.Began) >= briefMost):
		return n.Began
	}
	return at
}

func (f *Factory) briefNote(kind, program, session string) string {
	return f.runtime(briefFiles, kind+program+"-"+session+".json")
}

func (n briefNote) write() error {
	data, err := json.Marshal(n)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(n.path), 0o700); err != nil {
		return err
	}
	made := n.path + "." + newUUID()
	if err := writeSynced(made, data); err != nil {
		return err
	}
	return os.Rename(made, n.path)
}

func readBriefNote(path string) (n briefNote, err error) {
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &n)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		err = fmt.Errorf("%s cannot be read: remove it: %w", path, err)
	}
	n.path = path
	return n, err
}

func (n *briefNote) at(root string) {
	n.Checkout = root
	if dir, err := projectDir(); err == nil {
		if at, err := checkoutOf(dir); err == nil {
			n.Checkout = at
		}
	}
	n.Hookless = false
	if h := hooked[n.Program]; h != nil {
		_, n.Hookless = h.lacksBrief(n.Checkout)
	}
}

func BriefBegins(dir, program string) (ends func(error) error, err error) {
	nothing := func(error) error { return nil }
	around, session := sessionAround()
	if hooked[program] == nil {
		program = around
	}
	if program == "" {
		return nothing, nil
	}
	if program != around {
		session = ""
	}
	root, err := Find(dir)
	if err != nil {
		return nothing, nil
	}
	f := &Factory{Root: root}
	if inside, _, _, err := f.inside(); err != nil || inside != "" || !exists(f.runtime("ledger.db")) {
		return nothing, nil
	}
	n, err := readBriefNote(f.briefNote(ofBrief, program, session))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nothing, err
	}
	n.Program, n.Session, n.Began, n.Fault = program, session, time.Now().UTC(), ""
	n.at(root)
	if err := n.write(); err != nil {
		return nothing, err
	}
	return func(failed error) error {
		if failed != nil {
			n.Fault = cmp.Or(short(failed.Error()), "it failed")
		} else {
			n.Ended = time.Now().UTC()
		}
		return n.write()
	}, nil
}

func (f *Factory) Acted(program, session string) error {
	now := time.Now()
	own, err := readBriefNote(f.briefNote(ofBrief, program, session))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !own.Ended.IsZero() {
		return os.Chtimes(own.path, now, now)
	}
	act := briefNote{Program: program, Session: session, Acted: now.UTC(), path: f.briefNote(ofAct, program, session)}
	if err := os.Chtimes(act.path, now, now); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	notes, err := f.briefNotes()
	if err != nil {
		return err
	}
	if last := lastBriefs(notes)[program]; !last.Ended.IsZero() && last.Session == "" {
		return nil
	}
	act.at(f.Root)
	return act.write()
}

func (f *Factory) briefNotes() (notes []briefNote, unread error) {
	files, err := os.ReadDir(f.runtime(briefFiles))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		info, err := file.Info()
		var n briefNote
		if err == nil {
			n, err = readBriefNote(f.runtime(briefFiles, file.Name()))
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			unread = errors.Join(unread, err)
			continue
		}
		n.changed = info.ModTime()
		notes = append(notes, n)
	}
	return notes, unread
}

func lastBriefs(notes []briefNote) map[string]briefNote {
	last := map[string]briefNote{}
	for _, n := range notes {
		if n.Ended.After(last[n.Program].Ended) {
			last[n.Program] = n
		}
	}
	return last
}

func (f *Factory) roleless(now time.Time) (all []offers.Roleless, unread error) {
	notes, unread := f.briefNotes()
	last, grounds := lastBriefs(notes), map[string]briefNote{}
	for _, n := range notes {
		if at := n.ground(now); at.After(last[n.Program].Ended) && at.After(grounds[n.Program].ground(now)) {
			grounds[n.Program] = n
		}
	}
	for _, program := range slices.Sorted(maps.Keys(grounds)) {
		n := grounds[program]
		r := offers.Roleless{Program: program, Since: n.ground(now), Checkout: n.Checkout, Fault: n.Fault, NoHook: !slices.Contains(Briefed(), program)}
		if n.Hookless {
			r.Install = "satelle " + program + " install brief"
		}
		for _, own := range notes {
			if !n.Acted.IsZero() && own.Acted.IsZero() && own.Program == program && own.Session == n.Session {
				r.Fault = own.Fault
			}
		}
		all = append(all, r)
	}
	for _, n := range notes {
		if now.Sub(n.changed) > briefKept && n.path != last[n.Program].path && n.path != grounds[n.Program].path {
			os.Remove(n.path)
		}
	}
	return all, unread
}
