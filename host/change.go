package host

import (
	"context"
	"fmt"
	"os"
	"syscall"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
)

func Watching(program string) (*factory.ProgramWatch, error) {
	start, err := os.Stat(program)
	return &factory.ProgramWatch{Program: program, Start: start}, err
}

func (f *Factory) Watched(program, version string) (*lead.Exchange, error) {
	c := &lead.Exchange{Served: factory.Served{Program: program, Version: version, Process: os.Getpid(), Service: f.Lent != nil, Temporary: factory.TemporaryIn()}, File: f.Runtime("serve.json")}
	if f.Lent != nil {
		c.Watch = f.Lent.Watch
		return c, c.Write()
	}
	var err error
	if c.Watch, err = Watching(program); err != nil {
		return nil, err
	}
	return c, c.Write()
}

type Own struct{ watch *factory.ProgramWatch }

func OwnProgram() (*Own, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	watch, err := Watching(program)
	return &Own{watch}, err
}

func (o *Own) Next(ctx context.Context) (said string, fault error) {
	said, _, fault = o.watch.Next(ctx)
	return said, fault
}

func (o *Own) GoOn(args, environment []string) {
	err := fmt.Errorf("%s cannot be started: %w", o.watch.Program, syscall.Exec(o.watch.Program, args, environment))
	o.watch.Mu.Lock()
	defer o.watch.Mu.Unlock()
	o.watch.Good, o.watch.Bad, o.watch.Fault = nil, o.watch.Good, err
}
