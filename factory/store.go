package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	Schema    = 2
	Delivery  = "delivery"
	Workflows = "workflows"
)

func digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // internal inputs are JSON data types only
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *State) record(actor, op, subject, station, evidence string) {
	s.Sequence++
	s.Events = append(s.Events, Event{s.Sequence, actor, op, subject, station, evidence})
}

// A refusal normally rolls the transaction back. A detected fault is different:
// it must be visible to the next worker even though the command failed.
type refusal struct{ error }

func blocked(err error) error { return refusal{err} }

func blankState() *State {
	return &State{
		Schema: Schema, Blank: true,
		Items: map[string]*Item{}, Requests: map[string]*Request{},
		Candidates: map[string]*Candidate{}, Goals: map[string]*Goal{},
	}
}

// Init installs no workflow, repository binding, identity or role.
func Init(dir string) (*Factory, error) {
	return createState(dir, blankState())
}

// Commission is a one-time host operation, not a remote command or a
// permission granted by a workflow.
func (f *Factory) Commission(cfg Config, auth kernel.Authority) error {
	return f.update(func(s *State) error { return provision(s, cfg, auth) })
}

func provision(s *State, cfg Config, auth kernel.Authority) error {
	if !s.Blank {
		return errors.New("already commissioned; use configure for policy changes")
	}
	if cfg.Substrate != Delivery && cfg.Substrate != Workflows {
		return errors.New("select a substrate explicitly: workflows or delivery")
	}
	if err := verifyBindings(Config{}, cfg); err != nil {
		return err
	}
	s.Blank, s.Config, s.Authority = false, cfg, auth
	s.record("bootstrap", "create", cfg.Name, "", digest(cfg))
	return nil
}

// Create is the explicit one-step API for callers supplying both declarations.
func Create(dir string, cfg Config, auth kernel.Authority) (*Factory, error) {
	s := blankState()
	if err := provision(s, cfg, auth); err != nil {
		return nil, err
	}
	return createState(dir, s)
}

func createState(dir string, s *State) (*Factory, error) {
	if err := validateState(s); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f := &Factory{Dir: dir}
	err := f.locked(true, func() error {
		if _, err := os.Lstat(filepath.Join(dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return err
			}
			return fmt.Errorf("factory %s already exists", dir)
		}
		return f.save(s)
	})
	if err != nil {
		return nil, err
	}
	return f, nil
}

func Open(dir string) (*Factory, error) {
	f := &Factory{Dir: dir}
	if _, err := f.Snapshot(); err != nil {
		return nil, err
	}
	return f, nil
}

// ReadSnapshot is read-only even on an old or damaged directory. A rename
// never exposes a half-written state. Unknown data must not vanish on upgrade.
func ReadSnapshot(dir string) (*State, error) {
	file, err := hostfs.OpenSnapshot(filepath.Join(dir, "state.json"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	dec := json.NewDecoder(file)
	dec.DisallowUnknownFields()
	var s State
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("state.json: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("state.json: trailing data")
	}
	return &s, nil
}

func (f *Factory) Snapshot() (*State, error) {
	s, err := ReadSnapshot(f.Dir)
	if err != nil {
		return nil, err
	}
	if err := validateState(s); err != nil {
		return nil, err
	}
	return s, nil
}

func validateState(s *State) error {
	if s.Schema != Schema {
		return fmt.Errorf("state.json: schema %d, need %d; preview adoption first", s.Schema, Schema)
	}
	if s.Blank {
		if !reflect.DeepEqual(s, blankState()) {
			return errors.New("state.json: blank installation contains configuration, grants or work")
		}
		return nil
	}
	if strings.TrimSpace(s.Config.Name) == "" || len(s.Authority) == 0 {
		return errors.New("name and independent authority required")
	}
	if s.Config.LeaseSeconds < 0 || s.Config.LeaseSeconds > 86400 {
		return errors.New("LeaseSeconds must be between 0 (default) and 86400")
	}
	if s.Items == nil || s.Requests == nil || s.Candidates == nil || s.Goals == nil {
		return errors.New("state.json: missing collection")
	}
	if uint64(len(s.Events)) != s.Sequence {
		return errors.New("state.json: incomplete event history")
	}
	for n, event := range s.Events {
		if event.Sequence != uint64(n+1) {
			return fmt.Errorf("state.json: event %d out of sequence", n+1)
		}
	}
	switch s.Config.Substrate {
	case Workflows:
		return validateWorkflows(s)
	case Delivery, "": // Existing provisioned schema-2 delivery ledgers predate this field.
		if s.Config.Workflows != nil {
			return errors.New("delivery cannot silently ignore repository workflows")
		}
	default:
		return fmt.Errorf("unknown substrate %q", s.Config.Substrate)
	}
	if err := validateStory(s.Config); err != nil {
		return err
	}
	if err := validatePolicies(s.Config); err != nil {
		return err
	}
	for op := range s.Config.Delivery {
		if _, ok := deliveryRoles[op]; !ok {
			return fmt.Errorf("config.Delivery[%q]: unknown gate; use build, integrate, validate, release or close", op)
		}
	}
	for id, g := range s.Goals {
		if g == nil || g.ID != id || id == "" || len(g.Requirements) == 0 {
			return fmt.Errorf("state.json: invalid objective %q", id)
		}
	}
	for id, c := range s.Candidates {
		if c == nil || c.ID != id || id == "" || len(c.Items) == 0 {
			return fmt.Errorf("state.json: invalid candidate %q", id)
		}
	}
	for id, r := range s.Requests {
		if r == nil || r.ID != id || id == "" {
			return fmt.Errorf("state.json: invalid request %q", id)
		}
	}
	for id, it := range s.Items {
		if it == nil || it.ID != id || id == "" {
			return fmt.Errorf("state.json: invalid item %q", id)
		}
		if _, ok := s.Config.Repositories[it.Repo]; !ok && (it.Hold == nil || it.Hold.Obligation != "commission") {
			return fmt.Errorf("item %s: repository %q no longer declared", id, it.Repo)
		}
		if _, ok := s.Config.Flow.Stations[it.Station]; !ok {
			return fmt.Errorf("item %s: station %q no longer declared", id, it.Station)
		}
		if it.Hold != nil {
			if _, ok := s.Config.Flow.Stations[it.Hold.Station]; !ok {
				return fmt.Errorf("item %s: recovery station %q missing", id, it.Hold.Station)
			}
		}
	}
	return nil
}

// Lock a stable inode, not the state file (which is atomically replaced).
func (f *Factory) locked(create bool, fn func() error) error {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE
	}
	lock, err := os.OpenFile(filepath.Join(f.Dir, "lock"), flags, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := hostfs.Lock(lock); err != nil {
		return err
	}
	return fn()
}

func (f *Factory) update(fn func(*State) error) error {
	return f.locked(false, func() error {
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		result := fn(s)
		var stop refusal
		if result != nil && !errors.As(result, &stop) {
			return result
		}
		if err := validateState(s); err != nil {
			return err
		}
		if err := f.save(s); err != nil {
			return err
		}
		return result
	})
}

func (f *Factory) save(s *State) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return install(filepath.Join(f.Dir, "state.json"), b, false)
}

// Publishing is retryable across a crash between the external effect and
// the ledger commit. A conflicting artifact can never be overwritten.
func publishOnce(path string, data []byte) error {
	return install(path, data, true)
}

func install(path string, data []byte, once bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".satelle-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if once {
		err = os.Link(tmp.Name(), path)
		if errors.Is(err, os.ErrExist) {
			info, statErr := os.Lstat(path)
			if statErr != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("expected a regular publication at %s", path)
			}
			existing, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			if !bytes.Equal(data, existing) {
				return fmt.Errorf("publication conflict at %s", path)
			}
			err = nil
		}
	} else {
		err = hostfs.Replace(tmp.Name(), path)
	}
	if err != nil {
		return err
	}
	return hostfs.SyncDir(dir)
}
