//go:build unix

package testutil

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type places struct {
	dir  string
	of   string
	most int
	wait sync.Mutex

	mu    sync.Mutex
	spare bool
	held  map[string]*os.File
}

var shared *places

func Places(most int) (done func()) {
	p := &places{dir: filepath.Join(os.TempDir(), fmt.Sprintf("satelle-places-%d-%d", os.Getuid(), os.Getppid())), most: most, spare: true, held: map[string]*os.File{}}
	flag.Parse()
	given := false
	flag.Visit(func(f *flag.Flag) { given = given || f.Name == "test.parallel" })
	if !given {
		flag.Set("test.parallel", strconv.Itoa(math.MaxInt32))
	}
	own, err := p.free()
	if err != nil {
		panic(err)
	}
	clocks := &places{dir: p.dir, of: "clock-", most: realClocks, held: map[string]*os.File{}}
	shared, countsClock = p, func(t *testing.T) {
		clocks.givesTo(t)
		p.givesTo(t)
	}
	return func() {
		own.Close()
		p.clear(clocks)
	}
}

func Beside(t *testing.T) {
	t.Helper()
	t.Parallel()
	if shared != nil {
		shared.givesTo(t)
	}
}

func (p *places) givesTo(t *testing.T) {
	t.Helper()
	name := t.Name()
	for at := strings.LastIndexByte(name, '/'); at > 0; at = strings.LastIndexByte(name[:at], '/') {
		p.giveBack(name[:at])
	}
	if err := p.take(name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.giveBack(name) })
}

func (p *places) take(name string) error {
	p.wait.Lock()
	defer p.wait.Unlock()
	for {
		if p.takesSpare(name) {
			return nil
		}
		file, err := p.one()
		if err != nil {
			return err
		}
		if file != nil {
			p.mu.Lock()
			p.held[name] = file
			p.mu.Unlock()
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (p *places) takesSpare(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.spare {
		return false
	}
	p.spare, p.held[name] = false, nil
	return true
}

func (p *places) giveBack(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, holds := p.held[name]
	delete(p.held, name)
	if file != nil {
		file.Close()
	} else if holds {
		p.spare = true
	}
}

func (p *places) free() (*os.File, error) {
	for {
		if file, err := p.one(); file != nil || err != nil {
			return file, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (p *places) one() (*os.File, error) {
	for n := range p.most {
		if file, err := p.lock(n); file != nil || err != nil {
			return file, err
		}
	}
	return nil, nil
}

func (p *places) path(n int) string { return filepath.Join(p.dir, p.of+strconv.Itoa(n)) }

func (p *places) lock(n int) (*os.File, error) {
	if err := os.Mkdir(p.dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	file, err := os.OpenFile(p.path(n), os.O_CREATE|os.O_RDWR, 0o600)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil && p.stands(file, n) {
		return file, nil
	}
	file.Close()
	if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
		return nil, err
	}
	return nil, nil
}

func (p *places) stands(file *os.File, n int) bool {
	locked, err := file.Stat()
	if err != nil {
		return false
	}
	now, err := os.Stat(p.path(n))
	return err == nil && os.SameFile(locked, now)
}

func (p *places) clear(clocks *places) {
	var all []*os.File
	defer func() {
		for _, file := range all {
			file.Close()
		}
	}()
	for n := range p.most {
		file, err := p.lock(n)
		if file == nil || err != nil {
			return
		}
		all = append(all, file)
	}
	for n := range clocks.most {
		os.Remove(clocks.path(n))
	}
	for n := range p.most {
		os.Remove(p.path(n))
	}
	os.Remove(p.dir)
}
