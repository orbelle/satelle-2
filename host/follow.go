package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	release  = "release"
	fetching = 10 * time.Minute
)

type program struct {
	mu     sync.Mutex
	runs   *cloud.Program
	stays  string
	put    string
	file   os.FileInfo
	tried  map[string]error
	waits  bool
	turn   *cloud.Turn
	passed map[int64]int
}

func programOf(line string) *cloud.Program {
	words := strings.Fields(strings.TrimPrefix(line, programName))
	if len(words) == 0 {
		return nil
	}
	p := &cloud.Program{Version: words[0]}
	words = words[1:]
	if len(words) > 1 && words[0] == "commit" {
		p.Commit = words[1]
		words = words[2:]
	}
	p.Build = strings.Join(words, " ")
	return p
}

func (p *program) starts(line string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.runs, p.stays, p.put, p.file, p.tried = programOf(line), "", "", nil, map[string]error{}
	p.waits, p.turn, p.passed = false, nil, map[int64]int{}
}

func (p *program) refuse(file os.FileInfo, fault error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.put == "" || p.tried[p.put] != nil {
		return
	}
	if !unchanged(file, p.file) {
		fault = fmt.Errorf("%s was in place, and another file replaced it: %w", p.put, fault)
	}
	p.tried[p.put] = fault
}

func (p *program) puts(line string, file os.FileInfo) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.put, p.file = line, file
}

func (p *program) places(line string) func(fresh, path string) error {
	return func(fresh, path string) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		file, err := os.Stat(fresh)
		if err == nil {
			err = os.Rename(fresh, path)
		}
		if err == nil {
			p.put, p.file = line, file
		}
		return err
	}
}

func (f *Factory) running() *cloud.Program {
	f.able.mu.Lock()
	unread := f.able.unread
	f.able.mu.Unlock()
	f.program.mu.Lock()
	defer f.program.mu.Unlock()
	if f.program.runs == nil {
		return nil
	}
	p := *f.program.runs
	p.Unread, p.Stays, p.Waits = unread, f.program.stays, f.program.waits
	return &p
}

func (f *Factory) unreadable(ctx context.Context, source string) string {
	dir, err := f.substrate(ctx, source)
	if err != nil {
		return ""
	}
	if _, err = configIn(dir); err == nil {
		_, err = agentsIn(dir)
	}
	if err == nil {
		return ""
	}
	return veil(fmt.Sprintf("the applied commit %.12s: %v", source, err))
}

func (f *Factory) follows(ctx context.Context) (bool, error) {
	source, err := f.source()
	if err != nil {
		return false, err
	}
	dir, err := f.substrate(ctx, source)
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(filepath.Join(dir, configFile))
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

func (f *Factory) followPrime(ctx context.Context, path string, tell func(string)) {
	prime, found := cloud.PrimeOf(f.role.known())
	if !found {
		return
	}
	stays, waits := "", false
	if prime.This {
		f.givesTurn(ctx)
	} else {
		var err error
		if waits, err = f.comesTo(ctx, path, prime, tell); err != nil {
			stays = veil(err.Error())
		}
	}
	if ctx.Err() != nil {
		return
	}
	if stays != "" {
		tell("this machine does not follow the prime: " + stays)
	}
	f.program.mu.Lock()
	defer f.program.mu.Unlock()
	f.program.stays, f.program.waits = stays, waits
	if !prime.This {
		f.program.turn = nil
	}
}

func (p *program) given() *cloud.Turn {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.turn
}

func (f *Factory) givesTurn(ctx context.Context) {
	follows, err := f.follows(ctx)
	runs, hosts := f.running(), f.role.known()
	if err != nil || runs == nil || f.makesState() {
		return
	}
	p := &f.program
	p.mu.Lock()
	defer p.mu.Unlock()
	if !follows {
		p.turn = nil
		return
	}
	if p.turn != nil {
		h := cloud.Host{Gone: true}
		if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == p.turn.Host }); i >= 0 {
			h = hosts[i]
		}
		at := h.Runs()
		done := at != nil && at.Same(*runs) && h.Serves && !h.Making()
		if !done && at != nil && at.Stays == "" && !h.Stopped() && (!h.Gone || h.Making()) && time.Since(p.turn.Since) < fetching {
			return
		}
		if !done {
			p.passed[p.turn.Host]++
		}
		p.turn = nil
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
		return cmp.Or(cmp.Compare(p.passed[a.ID], p.passed[b.ID]), cmp.Compare(began[b.ID], began[a.ID]), cmp.Compare(a.ID, b.ID))
	})
	p.turn = &cloud.Turn{Host: first.ID, Release: line, Since: time.Now()}
	f.share.hurry.Store(true)
}

func isRelease(p cloud.Program) bool {
	parts := order(p.Version)
	return p.Build == release && parts != nil && parts[3] != 0
}

func laterRelease(to, at cloud.Program) bool {
	return isRelease(to) && order(at.Version) != nil && newerThan(to.Version, at.Version)
}

func (f *Factory) comesTo(ctx context.Context, path string, prime cloud.Host, tell func(string)) (waits bool, err error) {
	runs, to := f.running(), prime.Runs()
	if runs == nil || to != nil && to.Same(*runs) {
		return false, nil
	}
	follows, err := f.follows(ctx)
	if err != nil {
		return false, fmt.Errorf("whether it follows cannot be read: %w", err)
	}
	if !follows {
		return false, nil
	}
	if to == nil {
		return false, errors.New("the orchestrator does not say which satelle it runs")
	}
	line := to.String()
	if to.Build == "" {
		return false, fmt.Errorf("the orchestrator runs %s, and says no more than that number", line)
	}
	f.program.mu.Lock()
	fault, tried := f.program.tried[line]
	f.program.mu.Unlock()
	if tried {
		return false, fault
	}
	if turn := prime.Turn(); runs.Unread == "" && laterRelease(*to, *runs) && (turn.Host != f.role.this() || turn.Release != line) {
		return true, nil
	}
	err = f.install(ctx, path, *to, tell)
	if errors.Is(err, errChanging) || ctx.Err() != nil {
		return false, nil
	}
	f.program.mu.Lock()
	defer f.program.mu.Unlock()
	if at, tried := f.program.tried[line]; tried {
		return false, at
	}
	f.program.tried[line] = err
	return false, err
}

func (f *Factory) install(ctx context.Context, path string, to cloud.Program, tell func(string)) error {
	line := to.String()
	if !isRelease(to) {
		return fmt.Errorf("the orchestrator runs %s, which is no release", line)
	}
	if err := hasRelease(); err != nil {
		return err
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	letGo, err := holdProgram(path)
	if err != nil {
		return err
	}
	defer letGo()
	file, err := os.Stat(path)
	if err != nil {
		return err
	}
	said, err := versionOf(ctx, path)
	if err != nil {
		return err
	}
	if said == line {
		f.program.puts(line, file)
		return nil
	}
	at := programOf(said)
	if at == nil || order(at.Version) == nil {
		return fmt.Errorf("%s is %s, which has no number to compare with %s", path, said, line)
	}
	if !newerThan(to.Version, at.Version) {
		return fmt.Errorf("%s is %s, and the orchestrator runs %s, which is not newer", path, said, line)
	}
	ctx, cancel := context.WithTimeout(ctx, fetching)
	defer cancel()
	if err := put(ctx, path, to.Version, line, f.program.places(line)); err != nil {
		return err
	}
	tell(fmt.Sprintf("%s is now %s, as the prime runs it, and the one before is kept as %s", path, line, path+kept))
	return nil
}
