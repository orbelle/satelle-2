package auth

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/internal/hostfs"
)

// fileSubdirs are the directories of a file store, one per kind of record.
var fileSubdirs = []string{"accounts", "bindings", "tokens", "sessions", "codes", "grants", "refresh", "invitations", "clients", "revoked"}

// files keeps the records as one JSON file each under dir (mode 0700
// directories, files renamed into place), and device requests in memory.
type files struct {
	dir string
	mu  sync.Mutex

	devMu sync.Mutex
	mem   memDevices

	memNotes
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
	if err := hostfs.Sync(tmp); err != nil {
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
		if !ok || !validKey(name) && !grantID.MatchString(name) {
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

func (f *files) account(key string) (Account, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var a Account
	err := read(filepath.Join(f.dir, "accounts", key+".json"), &a)
	if errors.Is(err, os.ErrNotExist) {
		return Account{}, false, nil
	}
	return a, err == nil, err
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

// A file store serves one factory (a volume's), so its bindings are kept
// by account alone; each records its factory, and a view reads its own.

func (f *files) binding(keys []string, account string) (Binding, bool, error) {
	b, ok, err := f.bindingOf(account)
	if err != nil || !ok || keys != nil && !slices.Contains(keys, b.Factory) {
		return Binding{}, false, err
	}
	return b, true, nil
}

func (f *files) bindingOf(account string) (Binding, bool, error) {
	var b Binding
	err := read(filepath.Join(f.dir, "bindings", account+".json"), &b)
	if errors.Is(err, os.ErrNotExist) {
		return b, false, nil
	}
	return b, err == nil, err
}

func (f *files) bindingsOf(account string) ([]Binding, error) {
	b, ok, err := f.bindingOf(account)
	if err != nil || !ok {
		return nil, err
	}
	return []Binding{b}, nil
}

func (f *files) bindings(keys []string) ([]Binding, error) {
	all, err := f.allBindings()
	return slices.DeleteFunc(all, func(b Binding) bool { return keys != nil && !slices.Contains(keys, b.Factory) }), err
}

func (f *files) allBindings() ([]Binding, error) {
	if _, err := os.Stat(filepath.Join(f.dir, "bindings")); err != nil {
		return nil, err
	}
	_, out, err := readAll[Binding](f.dir, "bindings")
	return out, err
}

// adopt is nothing to do in a file store: it serves one factory, whose
// records name none.
func (f *files) adopt(id string) (string, error) { return id, nil }

func (f *files) bindOwner(b Binding) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.allBindings()
	if err != nil {
		return false, err
	}
	for _, o := range all {
		if o.Owner && b.Owner || o.Account == b.Account || o.Principal == b.Principal {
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

func (f *files) grants(bucket string) ([]TokenRecord, error) {
	if _, err := os.Stat(filepath.Join(f.dir, bucket)); err != nil {
		return nil, err
	}
	names, gs, err := readAll[Grant](f.dir, bucket)
	if err != nil {
		return nil, err
	}
	var out []TokenRecord
	for i, g := range gs {
		out = append(out, TokenRecord{ID: names[i], Grant: g})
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

func (f *files) signInPath(id string) string {
	return filepath.Join(f.dir, "grants", id+".json")
}

func (f *files) putSignIn(g GrantRecord) error {
	return f.write(f.signInPath(g.ID), g)
}

func (f *files) signIn(id string) (GrantRecord, bool, error) {
	var g GrantRecord
	err := read(f.signInPath(id), &g)
	if errors.Is(err, os.ErrNotExist) {
		return g, false, nil
	}
	return g, err == nil, err
}

func (f *files) signIns() ([]GrantRecord, error) {
	entries, err := os.ReadDir(filepath.Join(f.dir, "grants"))
	if err != nil {
		return nil, err
	}
	var out []GrantRecord
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !grantID.MatchString(id) {
			continue
		}
		g, ok, err := f.signIn(id)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, g)
		}
	}
	return out, nil
}

func (f *files) touchSignIn(id string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, ok, err := f.signIn(id)
	if err != nil || !ok {
		return err
	}
	g.LastUsed = at
	return f.write(f.signInPath(id), g)
}

func (f *files) putRefresh(id string, r Refresh) error {
	return f.write(filepath.Join(f.dir, bucketRefresh, id+".json"), r)
}

func (f *files) refresh(id string) (Refresh, bool, error) {
	var r Refresh
	err := read(filepath.Join(f.dir, bucketRefresh, id+".json"), &r)
	if errors.Is(err, os.ErrNotExist) {
		return r, false, nil
	}
	return r, err == nil, err
}

func (f *files) rotateRefresh(id string, at time.Time) (Refresh, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok, err := f.refresh(id)
	if err != nil || !ok || !r.Rotated.IsZero() {
		return r, ok, err
	}
	now := r
	now.Rotated = at
	return r, true, f.putRefresh(id, now)
}

func (f *files) revokeSignIn(id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	err := os.Remove(f.signInPath(id))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	errs := []error{}
	for _, bucket := range []string{bucketTokens, bucketRefresh} {
		f.each(bucket, func(path, grant string, _ time.Time) {
			if grant == id {
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				}
			}
		})
	}
	return err == nil, errors.Join(errs...)
}

func (f *files) pruneSignIns(now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	live := map[string]bool{}
	for _, bucket := range []string{bucketTokens, bucketRefresh} {
		f.each(bucket, func(path, grant string, expires time.Time) {
			if grant == "" {
				return
			}
			if !now.Before(expires) {
				_ = os.Remove(path)
			} else {
				live[grant] = true
			}
		})
	}
	entries, err := os.ReadDir(filepath.Join(f.dir, "grants"))
	if err != nil {
		return err
	}
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && grantID.MatchString(id) && !live[id] {
			_ = os.Remove(f.signInPath(id))
		}
	}
	return nil
}

func (f *files) grantOf(bucket, id string) (string, bool, error) {
	var rec struct {
		Grant string `json:"grant"`
	}
	err := read(filepath.Join(f.dir, bucket, id+".json"), &rec)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	return rec.Grant, err == nil && rec.Grant != "", err
}

// each calls fn with every record under bucket naming a grant: its path,
// grant id and expiry.
func (f *files) each(bucket string, fn func(path, grant string, expires time.Time)) {
	entries, err := os.ReadDir(filepath.Join(f.dir, bucket))
	if err != nil {
		return
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !validKey(name) {
			continue
		}
		path := filepath.Join(f.dir, bucket, e.Name())
		var rec struct {
			Grant   string    `json:"grant"`
			Expires time.Time `json:"expires"`
		}
		if read(path, &rec) == nil {
			fn(path, rec.Grant, rec.Expires)
		}
	}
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

func (f *files) invitationPath(id string) string {
	return filepath.Join(f.dir, "invitations", id+".json")
}

func (f *files) putInvitation(id string, inv Invitation) error {
	return f.write(f.invitationPath(id), inv)
}

func (f *files) redeemInvitation(id, account string, now time.Time, ok func(string) bool) (Binding, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var inv Invitation
	if err := read(f.invitationPath(id), &inv); errors.Is(err, os.ErrNotExist) {
		return Binding{}, ErrInvitationInvalid
	} else if err != nil {
		return Binding{}, err
	}
	if !inv.Accepted.IsZero() || !now.Before(inv.Expires) || ok != nil && !ok(inv.Factory) {
		return Binding{}, ErrInvitationInvalid
	}
	all, err := f.allBindings()
	if err != nil {
		return Binding{}, err
	}
	for _, o := range all {
		switch {
		case o.Account == account:
			return Binding{}, ErrAccountBound
		case o.Principal == inv.Principal:
			return Binding{}, ErrPrincipalBound
		}
	}
	b := Binding{Factory: inv.Factory, Account: account, Principal: inv.Principal, Created: now}
	if err := f.write(filepath.Join(f.dir, "bindings", account+".json"), b); err != nil {
		return Binding{}, err
	}
	inv.Accepted, inv.Account = now, account
	return b, f.write(f.invitationPath(id), inv)
}

func (f *files) unbind(keys []string, principal string) (Binding, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.bindings(keys)
	if err != nil {
		return Binding{}, false, err
	}
	for _, b := range all {
		if b.Principal != principal {
			continue
		}
		err := os.Remove(filepath.Join(f.dir, "bindings", b.Account+".json"))
		if errors.Is(err, os.ErrNotExist) {
			return Binding{}, false, nil
		}
		return b, err == nil, err
	}
	return Binding{}, false, nil
}

func (f *files) clientPath(id string) string {
	return filepath.Join(f.dir, "clients", clientKey(id)+".json")
}

func (f *files) registerClient(c MCPClient, max int, idle time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(filepath.Join(f.dir, "clients"), 0o700); err != nil {
		return false, err
	}
	names, all, err := readAll[MCPClient](f.dir, "clients")
	if err != nil {
		return false, err
	}
	live := 0
	for i, o := range all {
		if !o.LastUsed.After(idle) {
			if err := os.Remove(filepath.Join(f.dir, "clients", names[i]+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, err
			}
			continue
		}
		live++
	}
	if live >= max {
		return false, nil
	}
	return true, f.write(f.clientPath(c.ID), c)
}

func (f *files) client(id string) (MCPClient, bool, error) {
	var c MCPClient
	err := read(f.clientPath(id), &c)
	if errors.Is(err, os.ErrNotExist) {
		return c, false, nil
	}
	return c, err == nil && c.ID == id, err
}

func (f *files) touchClient(id string, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok, err := f.client(id)
	if err != nil || !ok {
		return err
	}
	c.LastUsed = at
	return f.write(f.clientPath(id), c)
}

func (f *files) putRevoked(r RevokedGrant) error {
	if err := os.MkdirAll(filepath.Join(f.dir, "revoked"), 0o700); err != nil {
		return err
	}
	return f.write(filepath.Join(f.dir, "revoked", r.ID+".json"), r)
}

func (f *files) revokedGrants() ([]RevokedGrant, error) {
	_, out, err := readAll[RevokedGrant](f.dir, "revoked")
	return out, err
}
