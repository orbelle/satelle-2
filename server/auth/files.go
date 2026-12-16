package auth

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// fileSubdirs are the directories of a file store, one per kind of record.
var fileSubdirs = []string{"accounts", "bindings", "tokens", "sessions", "codes"}

// files keeps the records as one JSON file each under dir (mode 0700
// directories, files renamed into place), and device requests in memory.
type files struct {
	dir string
	mu  sync.Mutex

	devMu sync.Mutex
	mem   memDevices
}

func openFiles(dir string) (*files, error) {
	for _, sub := range fileSubdirs {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	return &files{dir: dir}, nil
}

func (f *files) close() error { return nil }

func (f *files) write(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func read(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// readAll reads every <key>.json record of sub under dir, by name; a
// missing directory holds none.
func readAll[T any](dir, sub string) (names []string, records []T, err error) {
	entries, err := os.ReadDir(filepath.Join(dir, sub))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !validKey(name) {
			continue
		}
		var v T
		if err := read(filepath.Join(dir, sub, e.Name()), &v); err != nil {
			return nil, nil, err
		}
		names, records = append(names, name), append(records, v)
	}
	return names, records, nil
}

func (f *files) saveAccount(a Account) (Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := filepath.Join(f.dir, "accounts", a.Key()+".json")
	var old Account
	if err := read(path, &old); err == nil {
		a.Created = old.Created
	} else if !errors.Is(err, os.ErrNotExist) {
		return a, err
	}
	return a, f.write(path, a)
}

func (f *files) binding(account string) (Binding, bool, error) {
	var b Binding
	err := read(filepath.Join(f.dir, "bindings", account+".json"), &b)
	if errors.Is(err, os.ErrNotExist) {
		return b, false, nil
	}
	return b, err == nil, err
}

func (f *files) bindings() ([]Binding, error) {
	if _, err := os.Stat(filepath.Join(f.dir, "bindings")); err != nil {
		return nil, err
	}
	_, out, err := readAll[Binding](f.dir, "bindings")
	return out, err
}

func (f *files) bindOwner(b Binding) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.bindings()
	if err != nil {
		return false, err
	}
	for _, o := range all {
		if o.Owner || o.Account == b.Account || o.Principal == b.Principal {
			return false, nil
		}
	}
	return true, f.write(filepath.Join(f.dir, "bindings", b.Account+".json"), b)
}

func (f *files) putGrant(bucket, id string, g Grant) error {
	return f.write(filepath.Join(f.dir, bucket, id+".json"), g)
}

func (f *files) grant(bucket, id string) (Grant, bool, error) {
	var g Grant
	err := read(filepath.Join(f.dir, bucket, id+".json"), &g)
	if errors.Is(err, os.ErrNotExist) {
		return g, false, nil
	}
	return g, err == nil, err
}

func (f *files) grants(bucket string) ([]GrantRecord, error) {
	if _, err := os.Stat(filepath.Join(f.dir, bucket)); err != nil {
		return nil, err
	}
	names, gs, err := readAll[Grant](f.dir, bucket)
	if err != nil {
		return nil, err
	}
	var out []GrantRecord
	for i, g := range gs {
		out = append(out, GrantRecord{ID: names[i], Grant: g})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, nil
}

func (f *files) deleteGrant(bucket, id string) (bool, error) {
	err := os.Remove(filepath.Join(f.dir, bucket, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (f *files) putCode(id string, c Code) error {
	return f.write(filepath.Join(f.dir, "codes", id+".json"), c)
}

func (f *files) takeCode(id string) (Code, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var c Code
	path := filepath.Join(f.dir, "codes", id+".json")
	if err := read(path, &c); err != nil {
		return c, false, nil
	}
	if err := os.Remove(path); err != nil {
		return c, false, nil
	}
	return c, true, nil
}

// devices runs fn on the in-memory requests; fn's changes are applied to a
// copy and kept only when it succeeds.
func (f *files) devices(fn func(deviceTx) error) error {
	f.devMu.Lock()
	defer f.devMu.Unlock()
	work := f.mem.clone()
	if err := fn(&work); err != nil {
		return err
	}
	f.mem = work
	return nil
}

// memDevices holds device requests and wrong-code counts in memory.
type memDevices struct {
	reqs   map[string]deviceRequest // by SHA-256 of the device code
	failed map[string]failures      // by session or account
}

func (m memDevices) clone() memDevices {
	c := memDevices{reqs: make(map[string]deviceRequest, len(m.reqs)), failed: make(map[string]failures, len(m.failed))}
	for k, v := range m.reqs {
		c.reqs[k] = v
	}
	for k, v := range m.failed {
		c.failed[k] = v
	}
	return c
}

func (m *memDevices) purge(now time.Time) error {
	for k, d := range m.reqs {
		if !now.Before(d.Expires.Add(time.Minute)) {
			delete(m.reqs, k)
		}
	}
	for k, f := range m.failed {
		if f.lapsed(now) {
			delete(m.failed, k)
		}
	}
	return nil
}

func (m *memDevices) count() (int, error) { return len(m.reqs), nil }

func (m *memDevices) get(key string) (deviceRequest, bool, error) {
	d, ok := m.reqs[key]
	return d, ok, nil
}

func (m *memDevices) byUserCode(code string, now time.Time) (string, deviceRequest, bool, error) {
	if code == "" {
		return "", deviceRequest{}, false, nil
	}
	for k, d := range m.reqs {
		if subtle.ConstantTimeCompare([]byte(d.UserCode), []byte(code)) == 1 && d.State == devicePending && now.Before(d.Expires) {
			return k, d, true, nil
		}
	}
	return "", deviceRequest{}, false, nil
}

func (m *memDevices) put(key string, d deviceRequest) error {
	m.reqs[key] = d
	return nil
}

func (m *memDevices) remove(key string) error {
	delete(m.reqs, key)
	return nil
}

func (m *memDevices) failures(key string) (failures, bool, error) {
	f, ok := m.failed[key]
	return f, ok, nil
}

func (m *memDevices) putFailures(key string, f failures) error {
	m.failed[key] = f
	return nil
}
