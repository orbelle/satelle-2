package host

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
)

const (
	fetchFolder = "fetches"
	fetchAsked  = ".json"
	fetchAnswer = ".answer"
	fetchHeld   = ".git"
)

type fetchRequest struct{ Factory bool }

var errNoRun = errors.New("only the command of a step, its agent or what that starts fetches in this way: call git fetch")

func (f *Factory) Fetch(ctx context.Context, factory bool) error {
	_, item, run, err := f.inside()
	if err != nil {
		return untold(err)
	}
	if run == "" {
		return errNoRun
	}
	r, err := f.fetchesInto(ctx, item, factory)
	if err != nil {
		return err
	}
	if err := f.unchanged(ctx, r); err != nil {
		return err
	}
	remote, err := r.remote(ctx)
	if factory {
		remote, err = f.remote(ctx)
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bringing+answering)
	defer cancel()
	if !f.role.started {
		return r.takes(ctx, remote, remote)
	}
	at := f.runtime(fetchFolder, newUUID())
	defer dropFetch(at)
	asks, err := f.asksFetch(at, fetchRequest{factory})
	if err != nil {
		return err
	}
	defer asks.Close()
	if err := f.awaitsFetch(ctx, at); err != nil {
		return err
	}
	if err := f.unchanged(ctx, r); err != nil {
		return err
	}
	return r.takes(ctx, at+fetchHeld, remote)
}

func (f *Factory) fetchesInto(ctx context.Context, item string, factory bool) (Repository, error) {
	if factory {
		return Repository{Path: f.Root}, nil
	}
	p, err := f.place(ctx, item)
	if err == nil && !p.hasCommits() {
		err = fmt.Errorf("%s has no git repository to fetch", item)
	}
	return p.repository, err
}

func (r Repository) takes(ctx context.Context, from, remote string) error {
	_, err := r.tree().git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", from, "+refs/heads/*:refs/remotes/"+remote+"/*")
	return err
}

func (f *Factory) asksFetch(at string, what fetchRequest) (*os.File, error) {
	if !f.Serving() {
		return nil, NotNow{errors.New("satelle serve fetches for this, and it does not run")}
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
	for served := time.Now(); ; wait(ctx, between) {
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
			return NotNow{fmt.Errorf("satelle serve has not fetched it: %w", ctx.Err())}
		case time.Since(served) > answering:
			return NotNow{errors.New("satelle serve ended before it had fetched it")}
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

func (f *Factory) answersFetches(ctx context.Context, tell func(string), beside func(func())) {
	files, _ := filepath.Glob(f.runtime(fetchFolder, "*"))
	for _, file := range files {
		id, kind, _ := strings.Cut(filepath.Base(file), ".")
		if "."+kind == fetchAsked+".part" {
			continue
		}
		if _, busy := f.fetching.LoadOrStore(id, true); busy {
			continue
		}
		at := f.runtime(fetchFolder, id)
		pid, asked := fetcherOf(at + fetchAsked)
		if pid == 0 {
			dropFetch(at)
		}
		if pid == 0 || exists(at+fetchAnswer) {
			f.fetching.Delete(id)
			continue
		}
		beside(func() {
			defer f.fetching.Delete(id)
			fault := ""
			if err := f.fetchesFor(ctx, at+fetchHeld, pid, asked); err != nil {
				fault = veil(err.Error())
			}
			if ctx.Err() != nil {
				return
			}
			if err := replaceFile(at+fetchAnswer, fault); err != nil {
				tell("what was fetched for a command cannot be handed on: " + err.Error())
			}
		})
	}
}

func (f *Factory) fetchesFor(ctx context.Context, into string, pid int, asked []byte) error {
	var what fetchRequest
	if err := json.Unmarshal(asked, &what); err != nil {
		return fmt.Errorf("what is to be fetched cannot be read: %w", err)
	}
	above, err := ancestors(pid)
	if err != nil {
		return untold(err)
	}
	_, item, run := f.runAmong(above)
	if run == "" {
		return errNoRun
	}
	r, err := f.fetchesInto(ctx, item, what.Factory)
	if err != nil {
		return err
	}
	if err := f.unchanged(ctx, r); err != nil {
		return err
	}
	address, err := f.addressOf(ctx, item, r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	objects, err := r.tree().line(ctx, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return err
	}
	if err := errors.Join(os.RemoveAll(into), os.Mkdir(into, 0o700)); err != nil {
		return err
	}
	held := tree{dir: into, ceiling: filepath.Dir(into)}
	if _, err := held.git(ctx, "init", "--quiet", "--bare", "--template="); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(into, "objects", "info"), 0o700); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(into, "objects", "info", "alternates"), objects+"\n"); err != nil {
		return err
	}
	to, err := held.line(ctx, "ls-remote", "--get-url", address)
	if err != nil {
		return err
	}
	if to != address {
		return fmt.Errorf("git on this machine puts another address in the place of %s, and nothing is fetched from there: take url.NAME.insteadOf out of its settings", address)
	}
	_, err = held.git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", address, "+refs/heads/*:refs/heads/*")
	if err != nil {
		return err
	}
	heads, err := held.git(ctx, "for-each-ref", "--format=%(objectname)", "refs/heads/")
	f.fetchedRight(r, strings.Fields(heads))
	return err
}

func (f *Factory) addressOf(ctx context.Context, item string, r Repository) (string, error) {
	if r.URL != "" {
		return r.URL, nil
	}
	if r.Path != f.Root {
		name, err := f.target(item)
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("%s does not say with repositories.%s.url where it is fetched from", configFile, name)
	}
	address := os.Getenv("SATELLE_FACTORY_URL")
	if address == "" {
		return "", errors.New("SATELLE_FACTORY_URL does not say where the factory is fetched from")
	}
	return address, nil
}
