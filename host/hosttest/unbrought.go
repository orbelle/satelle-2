package hosttest

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
)

const Judges = "test -e made-$SATELLE_ITEM\necho $SATELLE_REVISION >> $stage/judged-$SATELLE_ITEM\n"

func (s *Site) BusyPrime() (fl *Fleet, a, b *Member) {
	s.T.Helper()
	flow := strings.Replace(TwoSteps, "command = \"hold\"\n", "command = \"hold\"\ngates = [\"seen\"]\n", 1)
	fl, a, b = s.Handing("", map[string]string{"small.toml": flow, "rules.toml": Seen}, map[string]string{"hold": PerHost, "look": Judges})
	fl.Works(a, "sto_busy")
	fl.Works(b, "sto_1")
	return fl, a, b
}

func (m *Member) unbroughtOf(id string) (found []factory.Unbrought) {
	m.T.Helper()
	f, err := host.Open(m.Root)
	Must(m.T, err)
	defer f.Close()
	now, err := f.Status(m.T.Context())
	Must(m.T, err)
	return slices.DeleteFunc(now.Unbrought, func(u factory.Unbrought) bool { return u.Item != id })
}

func (m *Member) Names(id string, wants func(factory.Unbrought) bool) (u factory.Unbrought) {
	m.T.Helper()
	m.Until("status names the work of "+id+" that waits", func() bool {
		found := m.unbroughtOf(id)
		if len(found) == 1 && wants(found[0]) {
			u = found[0]
			return true
		}
		return false
	})
	if u.Machine != 2 || u.Step != "first" || !u.Until.After(time.Now()) {
		m.T.Errorf("status says %+v of the work that waits", u)
	}
	return u
}

func (m *Member) Head(id string) string { return Git(m.T, m.WorkDir(id), "rev-parse", "HEAD") }

func (m *Member) IsRefused() (mended func()) {
	m.T.Helper()
	bare := filepath.Join(m.T.TempDir(), "refuses.git")
	Git(m.T, m.Child, "clone", "--quiet", "--bare", m.Child, bare)
	RefusesPushes(m.T, bare, "the token was replaced")
	Git(m.T, m.Child, "remote", "set-url", "--push", "origin", bare)
	return func() { Git(m.T, m.Child, "config", "--unset", "remote.origin.pushurl") }
}

func (fl *Fleet) AppliesUnseen(m *Member) (commit string, comes func()) {
	fl.T.Helper()
	bare := fl.Frozen(m)
	a := fl.Hosts[0]
	commit = a.Again()
	fl.Knows("the applied commit " + commit + " is not in ")
	return commit, func() { Git(fl.T, a.Root, "push", "--quiet", bare, "HEAD") }
}

func (m *Member) GoesOnFrom(id, commit string) {
	m.T.Helper()
	m.Once(id)
	first := m.Finished(id, "first")
	if len(first) == 0 || first[0].After == nil || first[0].After.ID != commit {
		m.T.Errorf("the first step of %s ended as %+v, and not at %s", id, first, commit)
	}
	if found := m.unbroughtOf(id); len(found) != 0 {
		m.T.Errorf("status still names %+v", found)
	}
}
