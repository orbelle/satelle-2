package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	mu    sync.Mutex
	runs  *cloud.Program
	stays string
	put   string
	file  os.FileInfo
	tried map[string]error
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
	p.Unread, p.Stays = unread, f.program.stays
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
	stays := ""
	if !prime.This {
		if err := f.comesTo(ctx, path, prime.Runs(), tell); err != nil {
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
	f.program.stays = stays
}

func (f *Factory) comesTo(ctx context.Context, path string, to *cloud.Program, tell func(string)) error {
	runs := f.running()
	if runs == nil || to != nil && to.Same(*runs) {
		return nil
	}
	follows, err := f.follows(ctx)
	if err != nil {
		return fmt.Errorf("whether it follows cannot be read: %w", err)
	}
	if !follows {
		return nil
	}
	if to == nil {
		return errors.New("the orchestrator does not say which satelle it runs")
	}
	line := to.String()
	if to.Build == "" {
		return fmt.Errorf("the orchestrator runs %s, and says no more than that number", line)
	}
	f.program.mu.Lock()
	fault, tried := f.program.tried[line]
	f.program.mu.Unlock()
	if tried {
		return fault
	}
	err = f.install(ctx, path, *to, tell)
	if errors.Is(err, errChanging) || ctx.Err() != nil {
		return nil
	}
	f.program.mu.Lock()
	defer f.program.mu.Unlock()
	if at, tried := f.program.tried[line]; tried {
		return at
	}
	f.program.tried[line] = err
	return err
}

func (f *Factory) install(ctx context.Context, path string, to cloud.Program, tell func(string)) error {
	line := to.String()
	if parts := order(to.Version); to.Build != release || parts == nil || parts[3] == 0 {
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
