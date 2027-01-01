package hosttest

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type Replaceable struct {
	*lead.Shift
	T           *testing.T
	Ctx         context.Context
	Said        cloudtest.Log
	NextProgram string
}

func (w *Trial) Replaceable(runs int) *Replaceable {
	w.T.Helper()
	dir := w.T.TempDir()
	program := filepath.Join(dir, "satelle")
	Write(w.T, program, "the program that runs")
	r := &Replaceable{T: w.T, NextProgram: program + ".next"}
	Write(w.T, r.NextProgram, fmt.Sprintf("#!/bin/sh\necho x >> %q\ntest $(wc -l < %q) -le %d && echo satelle 2.9.2\n", dir+"/asked", dir+"/asked", runs))
	Must(w.T, os.Chmod(r.NextProgram, 0o755))
	var cancel context.CancelFunc
	r.Ctx, cancel = context.WithCancel(context.Background())
	var err error
	r.Shift, err = w.Shift(r.Ctx, program, "satelle 2.9.1", factory.Once(func(s string) { r.Said.Write([]byte(s + "\n")) }))
	Must(w.T, err)
	w.T.Cleanup(func() { cancel(); r.Halt() })
	return r
}

func (r *Replaceable) Replace() {
	r.T.Helper()
	Must(r.T, os.Rename(r.NextProgram, r.Program))
}

func (r *Replaceable) UntilDone(what string, done func() bool) {
	r.T.Helper()
	testutil.Until(r.T, 10*time.Millisecond, what, done, r.Said.String)
}

func (w *Trial) Holds(open string) {
	w.T.Helper()
	Write(w.T, filepath.Join(w.Root, factory.Folder, "scripts", "small"), fmt.Sprintf("#!/bin/sh\nwhile [ ! -e %q ]; do sleep 0.05; done\necho it is so\n", open))
}

func (w *Trial) Counts(id string) map[string]int {
	w.T.Helper()
	events, err := w.Store.Read(0)
	Must(w.T, err)
	n := map[string]int{}
	for _, did := range Operations(events, id) {
		n[did]++
	}
	return n
}

func (m *Member) serveReplaceable() (replace func(), over chan error) {
	m.T.Helper()
	m.ServeNext("#!/bin/sh\necho satelle 2.9.2\n")
	return m.Replace, m.over
}

func (m *Member) Replace() { Must(m.T, os.Rename(m.Next, strings.TrimSuffix(m.Next, ".next"))) }

func (m *Member) ServeNext(next string) {
	m.T.Helper()
	m.Reopens()
	program := filepath.Join(m.T.TempDir(), "satelle")
	Write(m.T, program, "the program that runs")
	m.Next = program + ".next"
	Write(m.T, m.Next, next)
	Must(m.T, os.Chmod(m.Next, 0o755))
	ctx, cancel := context.WithCancel(context.Background())
	over := make(chan error, 1)
	m.over, m.Cancel = over, cancel
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		over <- whenFree(func() error {
			return m.ServeAs(ctx, program, cmp.Or(m.form, "satelle 2.9.1"), func(s string) {
				m.Said.Write([]byte(s + "\n"))
				if m.Hears != nil {
					m.Hears(s)
				}
			})
		})
	}()
	m.Stop = func() { cancel(); <-ended }
	m.T.Cleanup(m.Stop)
	m.Until("serve knows its program", func() bool { now, err := m.Served(); return err == nil && now.Program == program })
}

func (m *Member) GoesOn(over chan error) {
	m.T.Helper()
	var err error
	m.Until("serve goes on as the new program", func() bool {
		select {
		case err = <-over:
			return true
		default:
			return false
		}
	})
	if !errors.As(err, new(lead.Replaced)) {
		m.T.Fatalf("serve ended with %v\n%s", err, m.Said.String())
	}
	m.Stop()
	Must(m.T, m.Close())
	m.Factory, err = host.Open(m.Root)
	Must(m.T, err)
	m.ServeNow()
}

func (fl *Fleet) Shares() (a, b *Member, replace func(), over chan error) {
	fl.T.Helper()
	a, b = fl.Hosts[0], fl.Hosts[1]
	replace, over = b.serveReplaceable()
	fl.Ready()
	a.Until("the check of the prime passes", func() bool { return a.CheckNow().State == cloud.CheckPassed })
	a.RaiseAt("sto_1")
	a.Until("the prime works on the first", a.Started("sto_1"))
	a.RaiseAt("sto_2")
	a.Until("the other host works on the second", func() bool { return factory.Exists(filepath.Join(fl.Folder, "sto_2")) })
	if who := []string{a.Runs("sto_1"), a.Runs("sto_2")}; !slices.Equal(who, []string{"host 1", "host 2"}) {
		fl.T.Fatalf("the work is with %v", who)
	}
	b.Until("the other host knows of its work", b.Started("sto_2"))
	return a, b, replace, over
}

func (m *Member) Starts(id, step string) (n int) {
	m.T.Helper()
	for _, a := range m.Did(id, engine.OpStarted) {
		if a.Step == step && a.Gate == "" {
			n++
		}
	}
	return n
}

func (s *Site) Handing(config string, flows, scripts map[string]string) (fl *Fleet, a, b *Member) {
	s.T.Helper()
	s.Hands = true
	fl = s.Fleet(2, config, flows, scripts)
	fl.Ready()
	return fl, fl.Hosts[0], fl.Hosts[1]
}

func Agents(more string) map[string]string {
	return map[string]string{"small.toml": Works, "../skills/do.md": "Do it.\n", "../agents.toml": Coder, "rules.toml": more + "[[workflows.rule]]\nworkflow = \"small\"\n"}
}

func (m *Member) Overhears(what string) (found *atomic.Bool) {
	found = &atomic.Bool{}
	asked := func(r *http.Request) {
		data, err := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(data))
		if err == nil && strings.Contains(string(data), what) {
			found.Store(true)
		}
	}
	m.Asked.Store(&asked)
	return found
}

const AskedFlow = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"asked\"]\npass = \"last\"\n[steps.last]\nend = true\n"

func (s *Site) Asking() (fl *Fleet, a, b *Member) {
	s.T.Helper()
	return s.Handing("secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{"small.toml": AskedFlow,
		"rules.toml": "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\nsecrets = [\"ONE\"]\n[[workflows.rule]]\nworkflow = \"small\"\n"},
		map[string]string{"one": "cat ../one\n", "send": "true\n", "reply": "pwd >> $stage/replies\nwhile [ ! -e $stage/open ]; do sleep 0.1; done\necho \"it is so\"\n"})
}

func (m *Member) Keeps(value string) {
	m.T.Helper()
	Write(m.T, filepath.Join(filepath.Dir(m.Root), "one"), value+"\n")
	m.Able.Forget(factory.SecretOf("ONE"))
	m.Until("it has the secret", func() bool { return slices.Contains(m.Able.Offer(nil).Has, factory.SecretOf("ONE")) })
}

func (fl *Fleet) ChecksOnce(a *Member) {
	fl.T.Helper()
	Write(fl.T, filepath.Join(fl.Folder, "open"), "")
	a.Once("sto_1")
	if got := strings.Count(Read(fl.T, fl.Folder, "replies"), "\n"); got != 1 {
		fl.T.Errorf("the check ran %d times\n%s", got, a.Said.String())
	}
}
