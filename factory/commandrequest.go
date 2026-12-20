package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var ErrReplayed = errors.New("the request was committed before: its committed event is the reply")

const CommandWindow = 24 * time.Hour

const CommandsDir = "commands"

type CommandRequest struct {
	Hub, Actor, Key string
	Committed       Head
	Refusal         string
	Reply           json.RawMessage
	Replayed        bool
	At              time.Time
}

type CommandLedger interface {
	CommittedCommand(hub string, r CommandRequest) (CommandRequest, bool, error)
	CommitCommand(hub string, r CommandRequest, first bool, expected Head, events []Event, state *State) error
	KeepReply(r CommandRequest) error
}

func (f *Factory) committedCommand(store LedgerStore, hub string, r CommandRequest) (CommandRequest, bool, error) {
	if x, ok := commandLedger(store); ok {
		return x.CommittedCommand(hub, r)
	}
	return commandFiles(f.Dir).find(hub, r, time.Now())
}

func (f *Factory) commitCommand(store LedgerStore, hub string, r CommandRequest, first bool, expected Head, events []Event, state *State) error {
	if x, ok := commandLedger(store); ok {
		return x.CommitCommand(hub, r, first, expected, events, state)
	}
	if err := store.Commit(expected, events, state); err != nil {
		return err
	}
	return commandFiles(f.Dir).record(r, time.Now())
}

func (f *Factory) CommittedCommand(r CommandRequest) (CommandRequest, bool, error) {
	found, ok, err := f.committedCommand(f.ledger(), r.Hub, r)
	if ok {
		found.Hub, found.Replayed = r.Hub, true
	}
	return found, ok, err
}

func (f *Factory) KeepReply(r CommandRequest) error {
	if x, ok := commandLedger(f.ledger()); ok {
		return x.KeepReply(r)
	}
	return commandFiles(f.Dir).record(r, time.Now())
}

func commandLedger(store LedgerStore) (CommandLedger, bool) {
	if c, ok := store.(*CachedLedger); ok {
		if _, ok := c.Store.(CommandLedger); !ok {
			return nil, false
		}
	}
	x, ok := store.(CommandLedger)
	return x, ok
}

func (c *CachedLedger) CommittedCommand(hub string, r CommandRequest) (CommandRequest, bool, error) {
	if x, ok := c.Store.(CommandLedger); ok {
		return x.CommittedCommand(hub, r)
	}
	return r, false, fmt.Errorf("the ledger store %T keeps no command records", c.Store)
}

func (c *CachedLedger) CommitCommand(hub string, r CommandRequest, first bool, expected Head, events []Event, state *State) error {
	x, ok := c.Store.(CommandLedger)
	if !ok {
		return fmt.Errorf("the ledger store %T keeps no command records", c.Store)
	}
	err := x.CommitCommand(hub, r, first, expected, events, state)
	c.committed(expected, events, state, err)
	if err == nil {
		heldWrote(c, expected, events, state)
	}
	return err
}

func (c *CachedLedger) KeepReply(r CommandRequest) error {
	if x, ok := c.Store.(CommandLedger); ok {
		return x.KeepReply(r)
	}
	return fmt.Errorf("the ledger store %T keeps no command records", c.Store)
}

type commandFiles string

type commandFile struct {
	At        time.Time       `json:"at"`
	Hub       string          `json:"hub"`
	Actor     string          `json:"actor"`
	Key       string          `json:"key"`
	Committed Head            `json:"committed"`
	Refusal   string          `json:"refusal,omitempty"`
	Reply     json.RawMessage `json:"reply,omitempty"`
}

var commandPrune = struct {
	sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

func (d commandFiles) dir() string { return filepath.Join(string(d), CommandsDir) }

func (d commandFiles) path(hub, actor, key string) string {
	sum := sha256.Sum256([]byte(hub + "\x00" + actor + "\x00" + key))
	return filepath.Join(d.dir(), hex.EncodeToString(sum[:])+".json")
}

func (d commandFiles) find(hub string, r CommandRequest, now time.Time) (CommandRequest, bool, error) {
	if d == "" {
		return r, false, nil
	}
	b, err := os.ReadFile(d.path(hub, r.Actor, r.Key))
	if errors.Is(err, os.ErrNotExist) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	var rec commandFile
	if err := json.Unmarshal(b, &rec); err != nil {
		return r, false, fmt.Errorf("command record %s: %w", d.path(hub, r.Actor, r.Key), err)
	}
	if rec.Hub != hub || rec.Actor != r.Actor || rec.Key != r.Key || now.Sub(rec.At) > CommandWindow {
		return r, false, nil
	}
	return CommandRequest{Hub: hub, Actor: rec.Actor, Key: rec.Key, Committed: rec.Committed, Refusal: rec.Refusal, Reply: rec.Reply, At: rec.At}, true, nil
}

func (d commandFiles) record(r CommandRequest, now time.Time) error {
	if d == "" {
		return nil
	}
	if err := os.MkdirAll(d.dir(), 0o700); err != nil {
		return err
	}
	at := r.At
	if at.IsZero() {
		at = now
	}
	b, err := json.Marshal(commandFile{At: at, Hub: r.Hub, Actor: r.Actor, Key: r.Key, Committed: r.Committed, Refusal: r.Refusal, Reply: r.Reply})
	if err != nil {
		return err
	}
	path := d.path(r.Hub, r.Actor, r.Key)
	tmp, err := os.CreateTemp(d.dir(), ".record-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	d.prune(now)
	return nil
}

func (d commandFiles) prune(now time.Time) {
	commandPrune.Lock()
	last := commandPrune.last[string(d)]
	if now.Sub(last) < time.Hour {
		commandPrune.Unlock()
		return
	}
	commandPrune.last[string(d)] = now
	commandPrune.Unlock()
	entries, err := os.ReadDir(d.dir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err == nil && now.Sub(info.ModTime()) > CommandWindow+time.Hour {
			_ = os.Remove(filepath.Join(d.dir(), e.Name()))
		}
	}
}
