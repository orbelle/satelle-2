package factory

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/ledger"
)

// The observation log (SPEC 7, 9.3, 10.1, appendix D). Hook observations
// (would_refuse and hook.run from hooks, tripwire hits, session.seen and
// hook.gap, and an enforce refusal from a session no lease binds) are
// appended to runtime/observations/log.jsonl at the hub, one JSON line each,
// each line carrying the hash of the line before it. They are outside the
// hash chain: an observation does not read or rewrite state.json. The chain
// binds the log by observe.anchor events, which name a line and its hash.
// What moves or would hold an item stays in the chain: refused on a bound
// item, and would_refuse from gates and from satelle commit.

const (
	// OpObserveAnchor binds the observation log to the chain: the log's
	// last line, its hash and the count per operation since the anchor
	// before it.
	OpObserveAnchor = "observe.anchor"
	// AnchorAge and AnchorLines are when a command's transaction anchors
	// the log: the last anchor is older than AnchorAge, or AnchorLines or
	// more observations are unanchored.
	AnchorAge   = 15 * time.Minute
	AnchorLines = 500

	obsLogFile = "log.jsonl"
)

// ObsLine is one line of the observation log. Every key is present; the
// line's hash is sha256 over its bytes without the newline, and Prev is
// the hash of the line before it ("" for line 1).
type ObsLine struct {
	N        uint64          `json:"n"`
	ID       string          `json:"id"`
	At       string          `json:"at"`
	Actor    string          `json:"actor"`
	Host     string          `json:"host"`
	Session  string          `json:"session"`
	Op       string          `json:"op"`
	Subject  string          `json:"subject"`
	Epoch    uint64          `json:"epoch"`
	Evidence json.RawMessage `json:"evidence"`
	Prev     string          `json:"prev"`
	// Hash is the line's own hash, computed on read; never stored.
	Hash string `json:"-"`
}

// Anchor is an observe.anchor event's evidence.
type Anchor struct {
	// Line and Hash are the log's last line when the anchor was written.
	Line uint64 `json:"line"`
	Hash string `json:"hash"`
	// Offset is the byte length of the log through Line.
	Offset int64 `json:"offset,omitempty"`
	// From is the line the anchor before it covered (0 for the first).
	From uint64 `json:"from"`
	// Counts is the number of lines per operation after From through Line.
	Counts map[string]int `json:"counts"`
	Totals map[string]int `json:"totals,omitempty"`
}

func lineHash(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func ObsLineHash(b []byte) string { return lineHash(b) }

func (o ObsLine) Canonical() ([]byte, error) {
	if o.Evidence == nil {
		o.Evidence = json.RawMessage("null")
	}
	return json.Marshal(o)
}

func NextObsLine(line ObsLine, tail uint64, prev string) (ObsLine, []byte, error) {
	line.N, line.Prev, line.Hash = tail+1, prev, ""
	if line.Evidence == nil {
		line.Evidence = json.RawMessage("null")
	}
	evidence, err := json.Marshal(line.Evidence)
	if err != nil {
		return ObsLine{}, nil, err
	}
	line.Evidence = evidence
	b, err := line.Canonical()
	if err != nil {
		return ObsLine{}, nil, err
	}
	line.Hash = lineHash(b)
	return line, b, nil
}

func DecodeObsLine(raw []byte) (ObsLine, error) {
	var o ObsLine
	if err := json.Unmarshal(raw, &o); err != nil {
		return ObsLine{}, err
	}
	o.Hash = lineHash(raw)
	return o, nil
}

type ObservationLog interface {
	AppendObservation(line ObsLine, match ObsMatch, dup func(ObsLine) bool) (bool, error)
	ScanObservations(match ObsMatch, fn func(ObsLine) bool) error
	ObservationTail() (uint64, string, error)
}

type ObsMatch struct {
	After uint64
	Ops   []string
	ID    string
}

func (m ObsMatch) Matches(o ObsLine) bool {
	return o.N > m.After && (len(m.Ops) == 0 || slices.Contains(m.Ops, o.Op)) && (m.ID == "" || o.ID == m.ID)
}

func (m ObsMatch) needles() [][]byte {
	if m.ID != "" {
		return [][]byte{[]byte(strconv.Quote(m.ID))}
	}
	var out [][]byte
	for _, op := range m.Ops {
		out = append(out, needleOp(op))
	}
	return out
}

func ObservationLogOf(store LedgerStore) ObservationLog {
	switch st := store.(type) {
	case nil, failedStore:
		return nil
	case *FileStore:
		if st.Dir == "" {
			return nil
		}
		return fileLog{filepath.Join(st.Dir, "observations")}
	case *heldFile:
		return ObservationLogOf(st.fs)
	case *CachedLedger:
		return ObservationLogOf(st.Store)
	case ObservationLog:
		return st
	}
	return nil
}

func ScanAll(log ObservationLog, m ObsMatch) ([]ObsLine, error) {
	var out []ObsLine
	if log == nil {
		return nil, nil
	}
	err := log.ScanObservations(m, func(o ObsLine) bool {
		out = append(out, o)
		return true
	})
	return out, err
}

type fileLog struct{ dir string }

func (l fileLog) path() string { return filepath.Join(l.dir, obsLogFile) }

// locked runs fn under the log's own lock (never the store's: an
// observation takes only this one). With create unset, a log directory that
// does not exist runs nothing and returns nil.
func (l fileLog) locked(create bool, fn func() error) error {
	if create {
		if err := os.MkdirAll(l.dir, 0o700); err != nil {
			return err
		}
	} else if _, err := os.Stat(l.dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return lockDir(l.dir, true, fn)
}

// tail returns the last line's number and hash and the log's length; zeros
// for an empty or missing log. The caller holds the lock.
func (l fileLog) tail() (n uint64, hash string, size int64, err error) {
	f, err := os.Open(l.path())
	if errors.Is(err, os.ErrNotExist) {
		return 0, "", 0, nil
	}
	if err != nil {
		return 0, "", 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, "", 0, err
	}
	size = info.Size()
	if size == 0 {
		return 0, "", 0, nil
	}
	for chunk := int64(1 << 16); ; chunk *= 2 {
		start := max(0, size-chunk)
		buf := make([]byte, size-start)
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return 0, "", 0, err
		}
		if buf[len(buf)-1] != '\n' {
			return 0, "", 0, fmt.Errorf("observation log: the last line is incomplete (%s); satelle doctor reports it", l.path())
		}
		body := buf[:len(buf)-1]
		i := bytes.LastIndexByte(body, '\n')
		if i < 0 && start > 0 {
			continue
		}
		last := body[i+1:]
		var line ObsLine
		if err := json.Unmarshal(last, &line); err != nil {
			return 0, "", 0, fmt.Errorf("observation log: the last line does not parse: %w", err)
		}
		return line.N, lineHash(last), size, nil
	}
}

func (l fileLog) ObservationTail() (uint64, string, error) {
	var n uint64
	var hash string
	err := l.locked(false, func() error {
		var err error
		n, hash, _, err = l.tail()
		return err
	})
	return n, hash, err
}

func (l fileLog) AppendObservation(line ObsLine, m ObsMatch, dup func(ObsLine) bool) (bool, error) {
	written := false
	err := l.locked(true, func() error {
		if dup != nil {
			found := false
			err := l.scan(m.needles(), func(o ObsLine) bool {
				found = m.Matches(o) && dup(o)
				return !found
			})
			if err != nil || found {
				return err
			}
		}
		n, hash, _, err := l.tail()
		if err != nil {
			return err
		}
		_, b, err := NextObsLine(line, n, hash)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(l.path(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = f.Write(append(b, '\n'))
		if err == nil {
			err = hostfs.Sync(f)
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		written = err == nil
		return err
	})
	return written, err
}

func (l fileLog) ScanObservations(m ObsMatch, fn func(ObsLine) bool) error {
	return l.locked(false, func() error {
		return l.scan(m.needles(), func(o ObsLine) bool {
			if !m.Matches(o) {
				return true
			}
			return fn(o)
		})
	})
}

// scan calls fn on each line containing one of needles (every line when
// there are none), in order, until fn returns false. The caller holds the
// lock.
func (l fileLog) scan(needles [][]byte, fn func(ObsLine) bool) error {
	b, err := os.ReadFile(l.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	match := func(b []byte) bool {
		if len(needles) == 0 {
			return true
		}
		for _, n := range needles {
			if bytes.Contains(b, n) {
				return true
			}
		}
		return false
	}
	if !match(b) {
		return nil
	}
	for raw := range bytes.Lines(b) {
		raw = bytes.TrimSuffix(raw, []byte("\n"))
		if len(raw) == 0 || !match(raw) {
			continue
		}
		o, err := DecodeObsLine(raw)
		if err != nil {
			continue // doctor reports a damaged line; a scan skips it
		}
		if !fn(o) {
			return nil
		}
	}
	return nil
}

func (l fileLog) rawLines() ([][]byte, bool, error) {
	var raws [][]byte
	unterminated := false
	err := l.locked(false, func() error {
		b, err := os.ReadFile(l.path())
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		for raw := range bytes.Lines(b) {
			raws = append(raws, bytes.TrimSuffix(raw, []byte("\n")))
		}
		unterminated = len(b) > 0 && b[len(b)-1] != '\n'
		return err
	})
	return raws, unterminated, err
}

type rawLog interface {
	rawLines() ([][]byte, bool, error)
}

func rawLinesOf(log ObservationLog) ([][]byte, bool, error) {
	if r, ok := log.(rawLog); ok {
		return r.rawLines()
	}
	var raws [][]byte
	var failed error
	err := log.ScanObservations(ObsMatch{}, func(o ObsLine) bool {
		b, err := o.Canonical()
		if err != nil {
			failed = err
			return false
		}
		raws = append(raws, b)
		return true
	})
	return raws, false, errors.Join(err, failed)
}

// needleOp is the bytes every line of operation op contains.
func needleOp(op string) []byte { return []byte(`"op":` + strconv.Quote(op)) }

func (f *Factory) observationLog() ObservationLog { return ObservationLogOf(f.ledger()) }

func (f *Factory) ReadObservationLog(fn func(log io.Reader, size int64) error) (bool, error) {
	log := f.observationLog()
	if log == nil {
		return false, nil
	}
	if l, ok := log.(fileLog); ok {
		found := false
		err := l.locked(false, func() error {
			file, err := os.Open(l.path())
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			defer file.Close()
			info, err := file.Stat()
			if err != nil {
				return err
			}
			found = true
			return fn(io.LimitReader(file, info.Size()), info.Size())
		})
		return found, err
	}
	raws, _, err := rawLinesOf(log)
	if err != nil || len(raws) == 0 {
		return false, err
	}
	var buf bytes.Buffer
	for _, raw := range raws {
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	return true, fn(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
}

func ObservationLogPath(dir string) string {
	return fileLog{filepath.Join(dir, "observations")}.path()
}

// attach gives a state read through f the observation log to fold.
func (f *Factory) attach(s *State) *State {
	if s != nil {
		s.obs = f.observationLog()
	}
	return s
}

func (s *State) leaveObservationsUnanchored() { s.obs = nil }

// logged reports whether a hook observation goes to the observation log:
// session.seen, hook.gap, hook.run and tripwire always; would_refuse when a
// hook recorded it (its evidence names a harness; gates and satelle commit
// name none, and stay in the chain); refused when its subject is not an
// item of the ledger (an enforce refusal on a bound item is the input to
// SPEC 9.5's hold, so it stays on the item).
func logged(op string, evidence []byte, item bool) bool {
	switch op {
	case OpSessionSeen, OpHookGap, OpHookRun, OpTripwire:
		return true
	case OpWouldRefuse:
		var d struct {
			Harness string `json:"harness"`
		}
		return json.Unmarshal(evidence, &d) == nil && d.Harness != ""
	case OpRefused:
		return !item
	}
	return false
}

// logReady refuses an observation the hub's directory cannot take: no
// ledger there, a retired local writer, or a joined replica (the same
// checks the file store makes before a transaction).
func (f *Factory) logReady() error {
	var dir, path string
	switch store := f.ledger().(type) {
	case *FileStore:
		dir, path = store.Dir, store.path()
	case *SQLiteStore:
		dir, path = store.Dir, store.path()
	default:
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no ledger to observe into: %w", err)
	}
	if target, err := (&Factory{Dir: dir}).RetiredTo(); err != nil {
		return err
	} else if target != "" {
		return fmt.Errorf("local writer retired to %s; join the hub", target)
	}
	return refuseJoined(dir)
}

// obsLine attributes an observation to actor and this factory's origin.
func (f *Factory) obsLine(actor, id, op, subject string, epoch uint64, evidence []byte) ObsLine {
	now := time.Now()
	if f.EventClock != nil {
		now = f.EventClock()
	}
	host := f.Origin.Host
	if host == "" {
		host = hostname()
	}
	if id == "" {
		id = f.observationID()
	}
	return ObsLine{ID: id, At: now.UTC().Format(time.RFC3339Nano), Actor: actor, Host: host, Session: f.Origin.Session,
		Op: op, Subject: subject, Epoch: epoch, Evidence: json.RawMessage(evidence)}
}

func (f *Factory) observationID() string {
	if f.Entropy != nil {
		b := make([]byte, 16)
		if _, err := io.ReadFull(f.Entropy, b); err == nil {
			return "obs_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
		}
	}
	return "obs_" + strings.ToLower(rand.Text())
}

// evidenceEpoch is the lease epoch an observation's evidence names, if any.
func evidenceEpoch(evidence []byte) uint64 {
	var d struct {
		Epoch uint64 `json:"epoch"`
	}
	_ = json.Unmarshal(evidence, &d)
	return d.Epoch
}

func observeInLog(log ObservationLog, line ObsLine, once bool) (bool, error) {
	if !once {
		return log.AppendObservation(line, ObsMatch{}, nil)
	}
	dup := func(o ObsLine) bool { return o.Op == line.Op && o.Subject == line.Subject && o.Session == line.Session }
	return log.AppendObservation(line, ObsMatch{Ops: []string{line.Op}}, dup)
}

func observeOnce(log ObservationLog, line ObsLine, once bool) (bool, error) {
	if once {
		return log.AppendObservation(line, ObsMatch{Ops: []string{line.Op}}, func(o ObsLine) bool {
			return o.ID == line.ID || o.Op == line.Op && o.Subject == line.Subject && o.Session == line.Session
		})
	}
	return log.AppendObservation(line, ObsMatch{ID: line.ID}, func(o ObsLine) bool { return o.ID == line.ID })
}

// lastAnchor is the chain's last observe.anchor, and when it was written.
func lastAnchor(events []Event) (Anchor, time.Time, bool) {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Operation != OpObserveAnchor {
			continue
		}
		var a Anchor
		if json.Unmarshal([]byte(events[i].Evidence), &a) != nil {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, events[i].At)
		return a, at, true
	}
	return Anchor{}, time.Time{}, false
}

// anchorObservations appends one observe.anchor to the transaction when
// observations are unanchored and the last anchor is older than AnchorAge
// or AnchorLines or more lines behind (always, when none exists yet). A log
// it cannot read is left for doctor: anchoring never blocks a command.
func anchorObservations(s *State, log ObservationLog) {
	n, hash, err := log.ObservationTail()
	if err != nil || n == 0 {
		return
	}
	prev, at, ok := lastAnchor(s.Events[:s.scanEvents().anchor])
	if n <= prev.Line {
		return
	}
	if ok && s.wallNow().Sub(at) < AnchorAge && n-prev.Line < AnchorLines {
		return
	}
	totals := map[string]int{}
	after := prev.Line
	if ok && prev.Totals != nil {
		maps.Copy(totals, prev.Totals)
	} else {
		after = 0
	}
	counts := map[string]int{}
	err = log.ScanObservations(ObsMatch{After: after}, func(o ObsLine) bool {
		if o.N > n {
			return false
		}
		totals[o.Op]++
		if o.N > prev.Line {
			counts[o.Op]++
		}
		return true
	})
	if err != nil {
		return
	}
	s.record("satelle", OpObserveAnchor, s.HubID, "", mustJSON(Anchor{Line: n, Hash: hash, From: prev.Line, Counts: counts, Totals: totals}))
}

// ObsTampered is a log that no longer hashes to its own chain or to the
// anchors in the ledger: Line is the first line that does not.
type ObsTampered struct {
	Line   uint64
	Reason string
	// Anchored says an anchor in the chain covers Line.
	Anchored bool
}

func (e *ObsTampered) Error() string {
	what := "damaged (not yet anchored)"
	if e.Anchored {
		what = "tampered"
	}
	return fmt.Sprintf("observation log %s: line %d %s", what, e.Line, e.Reason)
}

// VerifyObservations checks the hub's observation log: each line's number
// and the hash of the line before it, and every observe.anchor in the
// chain against the line it names. It returns the number of lines, and an
// *ObsTampered naming the first line that no longer hashes to the anchored
// chain. A state with no log (a replica) verifies nothing.
func (s *State) VerifyObservations() (int, error) {
	if s.obs == nil {
		return 0, nil
	}
	raws, unterminated, err := rawLinesOf(s.obs)
	if err != nil {
		return 0, err
	}
	var anchored uint64
	var anchors []Anchor
	for _, e := range s.Events {
		var a Anchor
		if e.Operation == OpObserveAnchor && json.Unmarshal([]byte(e.Evidence), &a) == nil {
			anchors = append(anchors, a)
			anchored = max(anchored, a.Line)
		}
	}
	var first *ObsTampered
	report := func(line uint64, reason string) {
		if first == nil || line < first.Line {
			first = &ObsTampered{Line: line, Reason: reason}
		}
	}
	hashes := make([]string, len(raws))
	prev := ""
	for i, raw := range raws {
		n := uint64(i + 1)
		hashes[i] = lineHash(raw)
		var o ObsLine
		switch err := json.Unmarshal(raw, &o); {
		case err != nil:
			report(n, "does not parse")
		case o.N != n:
			report(n, fmt.Sprintf("holds line number %d: a line was removed, inserted or moved", o.N))
		case o.Prev != prev:
			if n == 1 {
				report(1, "names a line before the first")
			} else {
				report(n-1, fmt.Sprintf("no longer hashes to the prev recorded on line %d", n))
			}
		}
		prev = hashes[i]
	}
	if unterminated {
		report(uint64(len(raws)), "is incomplete: it does not end in a newline")
	}
	for _, a := range anchors {
		switch {
		case a.Line == 0:
		case a.Line > uint64(len(raws)):
			report(uint64(len(raws))+1, fmt.Sprintf("is missing: an anchor covers the log through line %d", a.Line))
		case hashes[a.Line-1] != a.Hash:
			report(a.Line, "no longer hashes to its observe.anchor")
		}
	}
	if first != nil {
		first.Anchored = first.Line <= anchored
		return len(raws), first
	}
	return len(raws), nil
}

// Observed is a hook observation as readers fold it: a chain event
// (recorded there before the log existed, or one that stays there) or a
// line of the observation log (ID set).
type Observed struct {
	Event
	// ID, Line and LineHash name a log line; empty for a chain event.
	ID       string
	Line     uint64
	LineHash string
}

// Ref is how satelle classify names it: the chain sequence, or the log
// line's observation ID.
func (o Observed) Ref() string {
	if o.ID != "" {
		return o.ID
	}
	return strconv.FormatUint(o.Sequence, 10)
}

// Ref names the observation a classification is about (Observed.Ref).
func (c Classification) Ref() string {
	if c.Observation != "" {
		return c.Observation
	}
	return strconv.FormatUint(c.Event, 10)
}

// AsObserved wraps chain events alone (no log), in chain order.
func AsObserved(events []Event) []Observed {
	out := make([]Observed, len(events))
	for i, e := range events {
		out[i] = Observed{Event: e}
	}
	return out
}

func (o ObsLine) observed() Observed {
	kind := ""
	if o.Actor == "satelle" {
		kind = ledger.KindSatelle
	}
	return Observed{Event: Event{At: o.At, Actor: o.Actor, ActorKind: kind, Session: o.Session, Host: o.Host,
		Operation: o.Op, Subject: o.Subject, Epoch: o.Epoch, Evidence: string(o.Evidence)},
		ID: o.ID, Line: o.N, LineHash: o.Hash}
}

// ObservationLines reads the hub's observation log (none on a replica):
// the lines of operations ops, or every line when none are named.
func (s *State) ObservationLines(ops ...string) ([]ObsLine, error) {
	return ScanAll(s.obs, ObsMatch{Ops: ops})
}

func (s *State) HoldsObservationLog() bool { return s.obs != nil }

// Observations is the chain's events merged, in time order, with the lines
// of the hub's observation log: what readers of hook observations fold, so
// that observations recorded in the chain before the log and those in the
// log read alike. Naming ops keeps only events and lines of those
// operations (and reads only those lines). On a replica it is the chain
// alone. When the log cannot be read it returns the chain alone with the
// error.
func (s *State) Observations(ops ...string) ([]Observed, error) {
	events := s.HeldEvents()
	if len(ops) != 0 {
		events = nil
		for _, e := range s.HeldEvents() {
			if slices.Contains(ops, e.Operation) {
				events = append(events, e)
			}
		}
	}
	lines, err := s.ObservationLines(ops...)
	if err != nil || len(lines) == 0 {
		return AsObserved(events), err
	}
	return mergeObserved(events, lines), nil
}

func mergeObserved(events []Event, lines []ObsLine) []Observed {
	when := func(at string) (time.Time, bool) {
		t, err := time.Parse(time.RFC3339Nano, at)
		return t, err == nil
	}
	out := make([]Observed, 0, len(events)+len(lines))
	i, j := 0, 0
	for i < len(events) || j < len(lines) {
		if i < len(events) && j < len(lines) {
			et, eok := when(events[i].At)
			lt, lok := when(lines[j].At)
			if !eok || lok && !lt.Before(et) {
				out = append(out, Observed{Event: events[i]})
				i++
			} else {
				out = append(out, lines[j].observed())
				j++
			}
			continue
		}
		if i < len(events) {
			out = append(out, Observed{Event: events[i]})
			i++
		} else {
			out = append(out, lines[j].observed())
			j++
		}
	}
	return out
}

// CountObserved counts hook observations of operation op in the chain and
// the hub's log, reading only the log lines that name op.
func (s *State) CountObserved(op string) (int, error) {
	n := len(s.IndexByOperation(op))
	if s.obs == nil {
		return n, nil
	}
	err := s.obs.ScanObservations(ObsMatch{Ops: []string{op}}, func(ObsLine) bool {
		n++
		return true
	})
	return n, err
}

func (s *State) SessionsRecorded() (int, error) {
	if s.obs != nil {
		return s.CountObserved(OpSessionSeen)
	}
	n := len(s.IndexByOperation(OpSessionSeen))
	if e, ok := s.LatestAnchor(); ok {
		var a Anchor
		if json.Unmarshal([]byte(e.Evidence), &a) == nil {
			n += a.Totals[OpSessionSeen]
		}
	}
	return n, nil
}

// findObservation is the log line with observation ID id.
func (s *State) findObservation(id string) (ObsLine, bool, error) {
	if s.obs == nil {
		return ObsLine{}, false, nil
	}
	lines, err := ScanAll(s.obs, ObsMatch{ID: id})
	if err != nil || len(lines) == 0 {
		return ObsLine{}, false, err
	}
	return lines[0], true, nil
}
