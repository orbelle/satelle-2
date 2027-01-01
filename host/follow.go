package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
)

const release = "release"

func (f *Factory) Unreadable(ctx context.Context, source string) string {
	dir, err := f.Substrate(ctx, source)
	if err != nil {
		return ""
	}
	if _, err = factory.ConfigIn(dir); err == nil {
		_, err = factory.AgentsIn(dir)
	}
	if err == nil {
		return ""
	}
	return factory.Veil(fmt.Sprintf("the applied commit %.12s: %v", source, err))
}

func (f *Factory) Follows(ctx context.Context) (bool, error) {
	source, err := f.Source()
	if err != nil {
		return false, err
	}
	dir, err := f.Substrate(ctx, source)
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(filepath.Join(dir, factory.ConfigFile))
	if err != nil {
		return false, err
	}
	var c struct {
		Machine struct {
			FollowPrime bool `toml:"follow_prime"`
		}
	}
	err = toml.Unmarshal(data, &c)
	return c.Machine.FollowPrime, err
}

func (f *Factory) FollowPrime(ctx context.Context, path string, tell func(string)) {
	prime, found := cloud.PrimeOf(f.Role.Known())
	if !found {
		return
	}
	stays, waits := "", false
	if prime.This {
		f.givesTurn(ctx)
	} else {
		var err error
		if waits, err = f.comesTo(ctx, path, prime, tell); err != nil {
			stays = factory.Veil(err.Error())
		}
	}
	if ctx.Err() != nil {
		return
	}
	if stays != "" {
		tell("this machine does not follow the prime: " + stays)
	}
	f.Program.Mu.Lock()
	defer f.Program.Mu.Unlock()
	f.Program.Stays, f.Program.Waits = stays, waits
	if !prime.This {
		f.Program.Turn = nil
	}
}

func (f *Factory) givesTurn(ctx context.Context) {
	follows, err := f.Follows(ctx)
	runs, hosts := f.Running(), f.Role.Known()
	if err != nil || runs == nil || f.MakesState() {
		return
	}
	p := &f.Program
	p.Mu.Lock()
	defer p.Mu.Unlock()
	if !follows {
		p.Turn = nil
		return
	}
	if p.Turn != nil {
		h := cloud.Host{Gone: true}
		if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == p.Turn.Host }); i >= 0 {
			h = hosts[i]
		}
		at := h.Runs()
		done := at != nil && at.Same(*runs) && h.Serves && !h.Making()
		if !done && at != nil && at.Stays == "" && !h.Stopped() && (!h.Gone || h.Making()) && time.Since(p.Turn.Since) < factory.Fetching {
			return
		}
		if !done {
			p.Passed[p.Turn.Host]++
		}
		p.Turn = nil
	}
	line := runs.String()
	began := map[int64]int{}
	for _, h := range hosts {
		if t := h.Turn(); !h.This && t.Release == line {
			began[t.Host] = 1
		}
	}
	var next []cloud.Host
	for _, h := range hosts {
		if at := h.Runs(); !h.This && !h.Gone && !h.Stopped() && at != nil && laterRelease(*runs, *at) && at.Stays == "" && at.Unread == "" {
			next = append(next, h)
		}
	}
	if len(next) == 0 {
		return
	}
	first := slices.MinFunc(next, func(a, b cloud.Host) int {
		return cmp.Or(cmp.Compare(p.Passed[a.ID], p.Passed[b.ID]), cmp.Compare(began[b.ID], began[a.ID]), cmp.Compare(a.ID, b.ID))
	})
	p.Turn = &cloud.Turn{Host: first.ID, Release: line, Since: time.Now()}
	f.Share.Hurry.Store(true)
}

func isRelease(p cloud.Program) bool {
	parts := factory.Order(p.Version)
	return p.Build == release && parts != nil && parts[3] != 0
}

func laterRelease(to, at cloud.Program) bool {
	return isRelease(to) && factory.Order(at.Version) != nil && factory.NewerThan(to.Version, at.Version)
}

func (f *Factory) comesTo(ctx context.Context, path string, prime cloud.Host, tell func(string)) (waits bool, err error) {
	runs, to := f.Running(), prime.Runs()
	if runs == nil || to != nil && to.Same(*runs) {
		return false, nil
	}
	follows, err := f.Follows(ctx)
	if err != nil {
		return false, fmt.Errorf("whether it follows cannot be read: %w", err)
	}
	if !follows {
		return false, nil
	}
	if to == nil {
		return false, errors.New("the lead does not say which satelle it runs")
	}
	line := to.String()
	if to.Build == "" {
		return false, fmt.Errorf("the lead runs %s, and says no more than that number", line)
	}
	f.Program.Mu.Lock()
	fault, tried := f.Program.Tried[line]
	f.Program.Mu.Unlock()
	if tried {
		return false, fault
	}
	if turn := prime.Turn(); runs.Unread == "" && laterRelease(*to, *runs) && (turn.Host != f.Role.This() || turn.Release != line) {
		return true, nil
	}
	err = f.install(ctx, path, *to, tell)
	if errors.Is(err, errChanging) || ctx.Err() != nil {
		return false, nil
	}
	f.Program.Mu.Lock()
	defer f.Program.Mu.Unlock()
	if at, tried := f.Program.Tried[line]; tried {
		return false, at
	}
	f.Program.Tried[line] = err
	return false, err
}

func (f *Factory) install(ctx context.Context, path string, to cloud.Program, tell func(string)) error {
	line := to.String()
	if !isRelease(to) {
		return fmt.Errorf("the lead runs %s, which is no release", line)
	}
	if err := hasRelease(); err != nil {
		return err
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	letGo, err := HoldProgram(path)
	if err != nil {
		return err
	}
	defer letGo()
	file, err := os.Stat(path)
	if err != nil {
		return err
	}
	said, err := factory.VersionOf(ctx, path)
	if err != nil {
		return err
	}
	if said == line {
		f.Program.Puts(line, file)
		return nil
	}
	at := factory.ProgramOf(said)
	if at == nil || factory.Order(at.Version) == nil {
		return fmt.Errorf("%s is %s, which has no number to compare with %s", path, said, line)
	}
	if !factory.NewerThan(to.Version, at.Version) {
		return fmt.Errorf("%s is %s, and the lead runs %s, which is not newer", path, said, line)
	}
	ctx, cancel := context.WithTimeout(ctx, factory.Fetching)
	defer cancel()
	if err := put(ctx, path, to.Version, line, f.Program.Places(line)); err != nil {
		return err
	}
	tell(fmt.Sprintf("%s is now %s, as the prime runs it, and the one before is kept as %s", path, line, path+kept))
	return nil
}
