package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/web"
)

const VerifyEvery = time.Minute

type ChainCheck struct {
	At     time.Time
	Seq    uint64
	Head   string
	Broken uint64
	Why    string
	Err    error
}

func (c ChainCheck) Line() string {
	switch {
	case c.Err != nil:
		return "The ledger could not be read to verify it: " + c.Err.Error()
	case c.Broken != 0:
		return fmt.Sprintf("Sequence %d does not match: %s. Every event from 1 to %d was recomputed.", c.Broken, c.Why, c.Seq)
	}
	return fmt.Sprintf("All %d hashes match: chain verified from 1 to %d, head %s.", c.Seq, c.Seq, c.Head)
}

func (c ChainCheck) Failed() bool { return c.Err != nil || c.Broken != 0 }

const (
	noteChainCheck   = "chain-check"
	attemptVerifyNow = "chain-verify"
	lastCheck        = "last"
	passedCheck      = "passed"
)

type chainChecks struct{ store *auth.Store }

type chainNote struct {
	At     time.Time `json:"at"`
	Seq    uint64    `json:"seq"`
	Head   string    `json:"head"`
	Broken uint64    `json:"broken,omitempty"`
	Why    string    `json:"why,omitempty"`
	Err    string    `json:"err,omitempty"`
}

func noteOf(c ChainCheck) chainNote {
	n := chainNote{At: c.At, Seq: c.Seq, Head: c.Head, Broken: c.Broken, Why: c.Why}
	if c.Err != nil {
		n.Err = c.Err.Error()
	}
	return n
}

func (n chainNote) check() ChainCheck {
	c := ChainCheck{At: n.At, Seq: n.Seq, Head: n.Head, Broken: n.Broken, Why: n.Why}
	if n.Err != "" {
		c.Err = errors.New(n.Err)
	}
	return c
}

func (c chainChecks) record(check ChainCheck) error {
	n := noteOf(check)
	if err := c.store.PutNote(noteChainCheck, lastCheck, n, time.Time{}, check.At); err != nil {
		return err
	}
	if check.Failed() {
		return nil
	}
	return c.store.PutNote(noteChainCheck, passedCheck, n, time.Time{}, check.At)
}

func (c chainChecks) latest() (last, passed ChainCheck) {
	for key, into := range map[string]*ChainCheck{lastCheck: &last, passedCheck: &passed} {
		var n chainNote
		if ok, err := c.store.Note(noteChainCheck, key, &n, time.Now()); err == nil && ok {
			*into = n.check()
		}
	}
	return last, passed
}

func (c chainChecks) admit(session string, now time.Time) bool {
	ok, err := c.store.Attempt(attemptVerifyNow, session, now, VerifyEvery, 1)
	return err == nil && ok
}

func (p *factoryPages) verifyChain(now time.Time) ChainCheck {
	events, err := p.hub.Factory.LedgerStore().ReadEvents(0, 0)
	check := ChainCheck{At: now, Err: err}
	if err == nil {
		check.Seq, check.Head = ledger.Head(events)
		check.Broken, check.Why = ledger.Mismatch(events)
	}
	_ = p.chain().record(check)
	return check
}

func sessionKey(r *http.Request) string {
	c, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(c.Value))
	return hex.EncodeToString(sum[:])
}

func (p *factoryPages) ledgerPath(slug string) string { return web.FactoryPath(slug) + "/ledger" }

func (p *factoryPages) chainView(slug string, s *factory.State, stale error) *web.Chain {
	seq, head := ledger.Head(s.Events)
	c := &web.Chain{Seq: seq, Head: head, Verify: p.ledgerPath(slug) + "/verify"}
	last, passed := p.chain().latest()
	if !passed.At.IsZero() {
		c.Checked, c.CheckedTo = passed.At.UTC().Format(time.RFC3339), passed.Seq
	}
	if last.Failed() {
		c.Failed, c.Broken = last.At.UTC().Format(time.RFC3339)+": "+last.Line(), last.Broken
	}
	if stale != nil {
		c.Stale = stale.Error()
	}
	return c
}

func (p *factoryPages) ledgerPage(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, stale error) {
	p.events(w, r, slug, s, "", p.chainView(slug, s, stale), http.StatusOK)
}

func (p *factoryPages) verifyNow(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, stale error) {
	if !p.chain().admit(sessionKey(r), time.Now()) {
		w.Header().Set("Retry-After", strconv.Itoa(int(VerifyEvery.Seconds())))
		http.Error(w, "Verify now runs at most once a minute per session; try again later", http.StatusTooManyRequests)
		return
	}
	check := p.verifyChain(time.Now())
	chain := p.chainView(slug, s, stale)
	chain.Result, chain.Broken = check.Line(), check.Broken
	p.events(w, r, slug, s, "", chain, http.StatusOK)
}

func (p *factoryPages) item(w http.ResponseWriter, slug string, s *factory.State, id, principal string, b auth.Browser) {
	it, err := frame.ItemOf(s, id, time.Now(), nil)
	if errors.Is(err, frame.ErrNoItem) {
		http.Error(w, "no item "+id+" in this factory's ledger", http.StatusNotFound)
		return
	}
	if err != nil {
		p.unavailable(w, err)
		return
	}
	if it.V1 != nil {
		if data, err := p.hub.Factory.Blob(it.V1.History); err == nil {
			_ = it.V1.Load(data)
		}
	}
	seq, head := ledger.Head(s.Events)
	v := web.ItemOf(slug, it, seq, head)
	v.Inbox = p.inbox(slug, s, id, principal, b)
	web.ItemPage(w, http.StatusOK, v)
}

func (p *factoryPages) itemText(w http.ResponseWriter, s *factory.State, id, field string) {
	it, err := frame.ItemOf(s, id, time.Now(), nil)
	if errors.Is(err, frame.ErrNoItem) || err == nil && it.Held == "stub" {
		http.Error(w, "no item "+id+" in this factory's ledger", http.StatusNotFound)
		return
	}
	if err != nil {
		p.unavailable(w, err)
		return
	}
	text := it.Body
	if field == "intent" {
		text = it.Intent
	}
	web.Body(w, field+".txt", []byte(text))
}

func blobDigest(name string) (string, bool) {
	sum := "sha256:" + strings.TrimPrefix(name, "sha256:")
	return sum, factory.ValidBlobDigest(sum)
}

func (p *factoryPages) blob(w http.ResponseWriter, r *http.Request, s *factory.State, name string) {
	sum, ok := blobDigest(name)
	if !ok || !frame.CitedBy(s.Events)[sum] {
		http.NotFound(w, r)
		return
	}
	data, err := p.hub.Factory.Blob(sum)
	if errors.Is(err, blobstore.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		p.unavailable(w, err)
		return
	}
	web.Body(w, strings.TrimPrefix(sum, "sha256:"), data)
}

func (p *factoryPages) itemEvents(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, id string) {
	if s.Items[id] == nil {
		http.Error(w, "no item "+id+" in this factory's ledger", http.StatusNotFound)
		return
	}
	p.events(w, r, slug, s, id, nil, http.StatusOK)
}

func (p *factoryPages) events(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, item string, chain *web.Chain, status int) {
	q := r.URL.Query()
	var after uint64
	if raw := q.Get("after"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			http.Error(w, "expected after=N", http.StatusBadRequest)
			return
		}
		after = n
	}
	v := web.EventsView{Slug: slug, Home: web.FactoryPath(slug), Op: q.Get("op"), Actor: q.Get("actor"), Chain: chain}
	if item == "" {
		v.Title, v.Action, v.Item, v.ItemFilter = "ledger", p.ledgerPath(slug), q.Get("item"), true
		v.Export = web.FactoryPath(slug) + "/ledger.jsonl?after=0"
	} else {
		v.Title, v.Action, v.Item = "events of "+item, web.ItemPath(slug, item)+"/events", item
	}
	more := false
	for _, e := range s.Events {
		if e.Sequence <= after || v.Op != "" && e.Operation != v.Op || v.Actor != "" && e.Actor != v.Actor ||
			v.Item != "" && e.Subject != v.Item {
			continue
		}
		if len(v.Rows) == web.EventsPerPage {
			more = true
			break
		}
		row := web.EventRow{Seq: e.Sequence, At: e.At, Actor: e.Actor, ActorKind: e.ActorKind, Host: e.Host, Session: e.Session,
			Op: e.Operation, Item: e.Subject, Station: e.Station, Epoch: e.Epoch, Evidence: e.EvidenceDigest(), Prev: e.Prev, Hash: e.Hash}
		if s.Items[e.Subject] != nil {
			row.ItemHref = web.ItemPath(slug, e.Subject)
		}
		v.Rows = append(v.Rows, row)
	}
	if more {
		next := url.Values{}
		for k, val := range map[string]string{"op": v.Op, "actor": v.Actor} {
			if val != "" {
				next.Set(k, val)
			}
		}
		if item == "" && v.Item != "" {
			next.Set("item", v.Item)
		}
		next.Set("after", strconv.FormatUint(v.Rows[len(v.Rows)-1].Seq, 10))
		v.Next = v.Action + "?" + next.Encode()
	}
	web.Events(w, status, v)
}

func (p *factoryPages) export(w http.ResponseWriter, r *http.Request, s *factory.State) {
	var after uint64
	if raw := r.URL.Query().Get("after"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			http.Error(w, "expected after=N", http.StatusBadRequest)
			return
		}
		after = n
	}
	seq, _ := ledger.Head(s.Events)
	if after > seq {
		http.Error(w, fmt.Sprintf("no events after %d: the head is at %d", after, seq), http.StatusConflict)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/jsonl; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, e := range s.Events[after:] {
		if err := enc.Encode(hub.Event{Envelope: e.Envelope(), Hash: e.Hash}); err != nil {
			return
		}
	}
}

func storyPage(page string) (string, string, bool) {
	rest, ok := strings.CutPrefix(page, "stories/")
	if !ok || rest == "" {
		return "", "", false
	}
	id, sub, _ := strings.Cut(rest, "/")
	if sub != "" && sub != "events" && sub != "body" && sub != "intent" && sub != "revise" && sub != "confirm" {
		return "", "", false
	}
	return id, sub, true
}

func (p *factoryPages) chain() chainChecks { return chainChecks{store: p.store} }
