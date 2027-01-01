package factory

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

const Fetching = 10 * time.Minute

type program struct {
	Mu     sync.Mutex
	runs   *cloud.Program
	Stays  string
	put    string
	file   os.FileInfo
	Tried  map[string]error
	Waits  bool
	Turn   *cloud.Turn
	Passed map[int64]int
}

func ProgramOf(line string) *cloud.Program {
	words := strings.Fields(strings.TrimPrefix(line, ProgramName))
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

func (p *program) Starts(line string) {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	p.runs, p.Stays, p.put, p.file, p.Tried = ProgramOf(line), "", "", nil, map[string]error{}
	p.Waits, p.Turn, p.Passed = false, nil, map[int64]int{}
}

func (p *program) Refuse(file os.FileInfo, fault error) {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	if p.put == "" || p.Tried[p.put] != nil {
		return
	}
	if !unchanged(file, p.file) {
		fault = fmt.Errorf("%s was in place, and another file replaced it: %w", p.put, fault)
	}
	p.Tried[p.put] = fault
}

func (p *program) Puts(line string, file os.FileInfo) {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	p.put, p.file = line, file
}

func (p *program) Places(line string) func(fresh, path string) error {
	return func(fresh, path string) error {
		p.Mu.Lock()
		defer p.Mu.Unlock()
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

func (f *Factory) Running() *cloud.Program {
	f.Able.Mu.Lock()
	unread := f.Able.Unread
	f.Able.Mu.Unlock()
	f.Program.Mu.Lock()
	defer f.Program.Mu.Unlock()
	if f.Program.runs == nil {
		return nil
	}
	p := *f.Program.runs
	p.Unread, p.Stays, p.Waits = unread, f.Program.Stays, f.Program.Waits
	return &p
}

func (p *program) Given() *cloud.Turn {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	return p.Turn
}
