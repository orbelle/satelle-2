package factory

import (
	"errors"
	"sync"
	"time"
)

var ErrReplayed = errors.New("the request was committed before: its committed event is the reply")

const CommandWindow = 24 * time.Hour

type CommandRequest struct {
	Actor, Key string
	Committed  Head
	Refusal    string
	Replayed   bool
}

type CommandLedger interface {
	CommittedCommand(hub string, r CommandRequest) (CommandRequest, bool, error)
	CommitCommand(hub string, r CommandRequest, first bool, expected Head, events []Event, state *State) error
}

func committedCommand(store LedgerStore, hub string, r CommandRequest) (CommandRequest, bool, error) {
	if x, ok := store.(CommandLedger); ok {
		return x.CommittedCommand(hub, r)
	}
	done, ok := localCommands.find(hub, r)
	return done, ok, nil
}

func commitCommand(store LedgerStore, hub string, r CommandRequest, first bool, expected Head, events []Event, state *State) error {
	if x, ok := store.(CommandLedger); ok {
		return x.CommitCommand(hub, r, first, expected, events, state)
	}
	if err := store.Commit(expected, events, state); err != nil {
		return err
	}
	localCommands.record(hub, r, time.Now())
	return nil
}

func (c *CachedLedger) CommittedCommand(hub string, r CommandRequest) (CommandRequest, bool, error) {
	return committedCommand(c.Store, hub, r)
}

func (c *CachedLedger) CommitCommand(hub string, r CommandRequest, first bool, expected Head, events []Event, state *State) error {
	err := commitCommand(c.Store, hub, r, first, expected, events, state)
	c.committed(expected, events, state, err)
	if err == nil {
		heldWrote(c, expected, events, state)
	}
	return err
}

type commandID struct{ hub, actor, key string }

type commandEntry struct {
	id  commandID
	at  time.Time
	req CommandRequest
}

type commandLog struct {
	mu      sync.Mutex
	byID    map[commandID]CommandRequest
	entries []commandEntry
}

var localCommands = &commandLog{byID: map[commandID]CommandRequest{}}

func (l *commandLog) find(hub string, r CommandRequest) (CommandRequest, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	done, ok := l.byID[commandID{hub, r.Actor, r.Key}]
	return done, ok
}

func (l *commandLog) record(hub string, r CommandRequest, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	expired := 0
	for expired < len(l.entries) && now.Sub(l.entries[expired].at) > CommandWindow {
		if current, ok := l.byID[l.entries[expired].id]; ok && current == l.entries[expired].req {
			delete(l.byID, l.entries[expired].id)
		}
		expired++
	}
	l.entries = append(l.entries[expired:], commandEntry{commandID{hub, r.Actor, r.Key}, now, r})
	l.byID[commandID{hub, r.Actor, r.Key}] = r
}
