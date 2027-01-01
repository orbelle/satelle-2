package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	FetchFolder = "fetches"
	fetchAsked  = ".json"
	fetchAnswer = ".answer"
	fetchHeld   = ".git"
)

type fetchRequest struct{ Factory bool }

var ErrNoRun = errors.New("only the command of a step, its agent or what that starts fetches in this way: call git fetch")

func (f *Factory) Fetch(ctx context.Context, made bool) error {
	_, item, run, err := f.Inside()
	if err != nil {
		return factory.Untold(err)
	}
	if run == "" {
		return ErrNoRun
	}
	r, err := f.fetchesInto(ctx, item, made)
	if err != nil {
		return err
	}
	remote, err := r.Remote(ctx)
	if made {
		remote, err = f.Remote(ctx)
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, factory.Bringing+factory.Answering)
	defer cancel()
	if !f.Role.Started {
		return r.Takes(ctx, remote, remote)
	}
	at := f.Runtime(FetchFolder, factory.NewUUID())
	defer dropFetch(at)
	asks, err := f.asksFetch(at, fetchRequest{made})
	if err != nil {
		return err
	}
	defer asks.Close()
	if err := f.awaitsFetch(ctx, at); err != nil {
		return err
	}
	return r.Takes(ctx, at+fetchHeld, remote)
}

func (f *Factory) fetchesInto(ctx context.Context, item string, made bool) (factory.Repository, error) {
	if made {
		return factory.Repository{Path: f.Root}, nil
	}
	p, err := f.Place(ctx, item)
	if err == nil && !p.HasCommits() {
		err = fmt.Errorf("%s has no git repository to fetch", item)
	}
	return p.Repository, err
}

func (f *Factory) asksFetch(at string, what fetchRequest) (*os.File, error) {
	if !f.Serving() {
		return nil, factory.NotNow{Why: errors.New("satelle serve fetches for this, and it does not run")}
	}
	text, err := json.Marshal(what)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		return nil, err
	}
	part := at + fetchAsked + ".part"
	file, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = file.Write(text)
	if err == nil {
		err = syscall.FcntlFlock(file.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK})
	}
	if err == nil {
		err = os.Rename(part, at+fetchAsked)
	}
	if err != nil {
		file.Close()
		os.Remove(part)
		return nil, err
	}
	return file, nil
}

func (f *Factory) awaitsFetch(ctx context.Context, at string) error {
	for served := time.Now(); ; factory.Wait(ctx, factory.Between) {
		if fault, err := os.ReadFile(at + fetchAnswer); err == nil {
			if len(fault) != 0 {
				return errors.New(string(fault))
			}
			return nil
		}
		if f.Serving() {
			served = time.Now()
		}
		switch {
		case ctx.Err() != nil:
			return factory.NotNow{Why: fmt.Errorf("satelle serve has not fetched it: %w", ctx.Err())}
		case time.Since(served) > factory.Answering:
			return factory.NotNow{Why: errors.New("satelle serve ended before it had fetched it")}
		}
	}
}

func dropFetch(at string) {
	for _, part := range []string{fetchAsked, fetchAnswer, fetchAnswer + ".part", fetchHeld} {
		os.RemoveAll(at + part)
	}
}

func fetcherOf(path string) (pid int, asked []byte) {
	if about, err := os.Lstat(path); err != nil || !about.Mode().IsRegular() {
		return 0, nil
	}
	file, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, nil
	}
	defer file.Close()
	lock := syscall.Flock_t{Type: syscall.F_WRLCK}
	if err := syscall.FcntlFlock(file.Fd(), syscall.F_GETLK, &lock); err != nil || lock.Type == syscall.F_UNLCK {
		return 0, nil
	}
	asked, _ = io.ReadAll(io.LimitReader(file, 1<<10))
	return int(lock.Pid), asked
}

func (f *Factory) AnswersFetches(ctx context.Context, tell func(string), beside func(func())) {
	files, _ := filepath.Glob(f.Runtime(FetchFolder, "*"))
	for _, file := range files {
		id, kind, _ := strings.Cut(filepath.Base(file), ".")
		if "."+kind == fetchAsked+".part" {
			continue
		}
		if _, busy := f.fetching.LoadOrStore(id, true); busy {
			continue
		}
		at := f.Runtime(FetchFolder, id)
		pid, asked := fetcherOf(at + fetchAsked)
		if pid == 0 {
			dropFetch(at)
		}
		if pid == 0 || factory.Exists(at+fetchAnswer) {
			f.fetching.Delete(id)
			continue
		}
		beside(func() {
			defer f.fetching.Delete(id)
			fault := ""
			if err := f.FetchesFor(ctx, at+fetchHeld, pid, asked); err != nil {
				fault = factory.Veil(err.Error())
			}
			if ctx.Err() != nil {
				return
			}
			if err := factory.ReplaceFile(at+fetchAnswer, fault); err != nil {
				tell("what was fetched for a command cannot be handed on: " + err.Error())
			}
		})
	}
}

func (f *Factory) FetchesFor(ctx context.Context, into string, pid int, asked []byte) error {
	var what fetchRequest
	if err := json.Unmarshal(asked, &what); err != nil {
		return fmt.Errorf("what is to be fetched cannot be read: %w", err)
	}
	above, err := factory.Ancestors(pid)
	if err != nil {
		return factory.Untold(err)
	}
	_, item, run := f.RunAmong(above)
	if run == "" {
		return ErrNoRun
	}
	r, err := f.fetchesInto(ctx, item, what.Factory)
	if err != nil {
		return err
	}
	address, err := f.addressOf(ctx, item, r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, factory.Bringing)
	defer cancel()
	objects, err := r.Tree().Line(ctx, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return err
	}
	if err := errors.Join(os.RemoveAll(into), os.Mkdir(into, 0o700)); err != nil {
		return err
	}
	held := factory.Tree{Dir: into, Ceiling: filepath.Dir(into)}
	if _, err := held.Git(ctx, "init", "--quiet", "--bare", "--template="); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(into, "objects", "info"), 0o700); err != nil {
		return err
	}
	if err := factory.WriteFile(filepath.Join(into, "objects", "info", "alternates"), objects+"\n"); err != nil {
		return err
	}
	to, err := held.Line(ctx, "ls-remote", "--get-url", address)
	if err != nil {
		return err
	}
	if to != address {
		return fmt.Errorf("git on this machine puts another address in the place of %s, and nothing is fetched from there: take url.NAME.insteadOf out of its settings", address)
	}
	_, err = held.Git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", address, "+refs/heads/*:refs/heads/*")
	return err
}

func (f *Factory) addressOf(ctx context.Context, item string, r factory.Repository) (string, error) {
	if r.URL != "" {
		return r.URL, nil
	}
	if r.Path != f.Root {
		name, err := f.Target(item)
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("%s does not say with repositories.%s.url where it is fetched from", factory.ConfigFile, name)
	}
	address := os.Getenv("SATELLE_FACTORY_URL")
	if address == "" {
		return "", errors.New("SATELLE_FACTORY_URL does not say where the factory is fetched from")
	}
	return address, nil
}
