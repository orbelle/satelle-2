package factory

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

const GitAsks = "SATELLE_GIT_ASKS"

const renews = 10 * time.Minute

const AskAgainAfter = 2 * time.Second

const SlowServer = 5 * time.Second

const oneTry = 30 * time.Second

const redials = 100 * time.Millisecond

var TokenWait = 2 * time.Minute

func GitLimit() time.Duration {
	if fromServer() {
		return Trying + TokenWait
	}
	return Trying
}

type tokenTry struct {
	began time.Time
	done  chan struct{}
	given cloud.GitToken
	err   error
}

type GitTokens struct {
	Life   context.Context
	Ask    func(context.Context) (cloud.GitToken, error)
	mu     sync.Mutex
	kept   cloud.GitToken
	now    *tokenTry
	failed time.Time
	fault  error
	left   bool
}

func tokenFor(given cloud.GitToken, host string) (string, error) {
	switch given.Host {
	case "":
		return "", errors.New("the server does not say which address its git token is for, so it is not used: it needs a newer satelle-server")
	case host:
		return given.Token, nil
	}
	return "", fmt.Errorf("the server gives a git token for %s, and none for %s", given.Host, host)
}

func (g *GitTokens) look() (kept cloud.GitToken, now *tokenTry, fault error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	left := time.Until(g.kept.Ends)
	if left > 0 {
		kept = g.kept
	}
	if left > renews {
		return kept, nil, nil
	}
	if g.now == nil && time.Since(g.failed) >= AskAgainAfter {
		g.now = &tokenTry{began: time.Now(), done: make(chan struct{})}
		go g.tries(g.now)
	}
	return kept, g.now, g.fault
}

func (g *GitTokens) tries(now *tokenTry) {
	ctx, cancel := context.WithTimeout(g.Life, oneTry)
	defer cancel()
	now.given, now.err = g.Ask(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = nil
	switch {
	case now.err != nil && client.Away(now.err):
		g.failed, g.fault = time.Now(), now.err
	case now.err == nil && now.given.Host != "":
		g.kept = now.given
	}
	close(now.done)
}

func (g *GitTokens) Give(ctx context.Context, host string, began time.Time) (string, error) {
	var last error
	over := began.Add(TokenWait)
	for {
		kept, now, fault := g.look()
		good := kept.Token != ""
		if now == nil && good {
			return tokenFor(kept, host)
		}
		until, done := over, (chan struct{})(nil)
		switch {
		case now == nil:
			last = fault
			if again := time.Now().Add(AskAgainAfter / 10); again.Before(over) {
				until = again
			}
		case good:
			until, done = now.began.Add(SlowServer), now.done
		default:
			done = now.done
		}
		late := time.NewTimer(time.Until(until))
		select {
		case <-ctx.Done():
			late.Stop()
			return "", ctx.Err()
		case <-done:
			late.Stop()
			if now.err == nil {
				return tokenFor(now.given, host)
			}
			if !client.Away(now.err) {
				return "", now.err
			}
			last = now.err
		case <-late.C:
			if good && g.holds(kept.Token) {
				return tokenFor(kept, host)
			}
		}
		if !good && !time.Now().Before(over) {
			return "", noTokenSince(last)
		}
	}
}

func noTokenSince(last error) error {
	if last == nil {
		return fmt.Errorf("the server did not answer within %s", TokenWait)
	}
	return fmt.Errorf("%w; it was asked again for %s", last, TokenWait)
}

func (g *GitTokens) holds(token string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.kept.Token == token
}

func (g *GitTokens) refused(token string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.kept.Token == token {
		g.kept = cloud.GitToken{}
	}
}

func (g *GitTokens) hasLeft() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.left
}

type GitAsked struct {
	Word  string
	Does  string
	Host  string    `json:",omitempty"`
	Token string    `json:",omitempty"`
	Began time.Time `json:",omitzero"`
}

type gitAnswer struct {
	Token string `json:",omitempty"`
	Fault string `json:",omitempty"`
}

type gitPlace struct {
	File string
	Dir  string
	Word string
	Kept cloud.GitToken `json:",omitzero"`
}

func (p gitPlace) Socket() string { return filepath.Join(p.Dir, "git") }

type gitKeeper struct {
	GitTokens
	gitPlace
	listener *net.UnixListener
	end      func()
	calls    sync.WaitGroup
}

var GitKept atomic.Pointer[gitKeeper]

func asksKeeper() []string {
	k := GitKept.Load()
	if k == nil {
		return nil
	}
	return []string{fmt.Sprintf("%s=%d %s %s", GitAsks, os.Getpid(), k.Word, k.Socket())}
}

func (f *Factory) opensGitPlace() (p gitPlace, l *net.UnixListener, err error) {
	p = gitPlace{File: f.Runtime("running", "git-"+NewUUID()[:8]), Word: rand.Text()}
	if p.Dir, err = f.Folder(p.File); err != nil {
		return p, nil, err
	}
	if l, err = net.ListenUnix("unix", &net.UnixAddr{Name: p.Socket(), Net: "unix"}); err != nil {
		f.Removes(p.File, p.Dir)
		return p, nil, err
	}
	l.SetUnlinkOnClose(false)
	return p, l, nil
}

func (r *Handover) gitPlace() (p gitPlace, l *net.UnixListener, err error) {
	file := inherited(r.GitAsked)
	defer file.Close()
	data, err := Poured(r.GitKept)
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	if err != nil {
		return p, nil, err
	}
	taken, err := net.FileListener(file)
	if err != nil {
		return p, nil, err
	}
	l, is := taken.(*net.UnixListener)
	if !is {
		taken.Close()
		return p, nil, errors.New("it is no socket of this machine")
	}
	return p, l, nil
}

func (f *Factory) KeepsGitToken(r *Handover, mine bool, tell func(string)) (done func()) {
	os.Unsetenv(GitAsks)
	if !fromServer() || !startedHere() {
		return func() {}
	}
	var place gitPlace
	var listener *net.UnixListener
	var err error
	if mine && r.GitAsked != 0 {
		if place, listener, err = r.gitPlace(); err != nil {
			tell("the git token that the program before this one kept is not known: " + err.Error())
		}
	}
	if listener == nil {
		if place, listener, err = f.opensGitPlace(); err != nil {
			tell("no git token of the server can be kept, so each call of git asks the server: " + err.Error())
			return func() {}
		}
	}
	life, end := context.WithCancel(context.Background())
	k := &gitKeeper{GitTokens: GitTokens{Life: life, Ask: tokenOfServer, kept: place.Kept}, gitPlace: place, listener: listener, end: end}
	Conceal(k.Word)
	Conceal(k.kept.Token)
	f.Git = k
	GitKept.Store(k)
	k.calls.Go(k.serves)
	return func() {
		GitKept.CompareAndSwap(k, nil)
		k.end()
		k.listener.Close()
		k.calls.Wait()
		if !f.Share.Over() {
			f.Removes(k.File, k.Dir)
		}
	}
}

func (k *gitKeeper) Lends(r *Handover, l *Loans) error {
	if k == nil {
		return nil
	}
	k.mu.Lock()
	k.left = true
	place := k.gitPlace
	place.Kept = k.kept
	k.mu.Unlock()
	data, err := json.Marshal(place)
	if err != nil {
		return err
	}
	if r.GitKept, err = l.Text(data); err != nil {
		return err
	}
	file, err := k.listener.File()
	if err != nil {
		return err
	}
	defer file.Close()
	r.GitAsked, err = l.file(file)
	return err
}

func (k *gitKeeper) Stays() {
	if k != nil {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.left = false
	}
}

func (k *gitKeeper) serves() {
	for k.Life.Err() == nil {
		conn, err := k.listener.Accept()
		if err != nil {
			Wait(k.Life, Between)
			continue
		}
		k.calls.Go(func() { k.answers(conn) })
	}
}

func (k *gitKeeper) answers(conn net.Conn) {
	ctx, cancel := context.WithCancel(k.Life)
	defer cancel()
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	var asked GitAsked
	conn.SetReadDeadline(time.Now().Add(SlowServer))
	if json.NewDecoder(io.LimitReader(conn, 64<<10)).Decode(&asked) != nil {
		return
	}
	conn.SetReadDeadline(time.Time{})
	go func() {
		io.Copy(io.Discard, conn)
		cancel()
	}()
	var answer gitAnswer
	switch {
	case subtle.ConstantTimeCompare([]byte(asked.Word), []byte(k.Word)) != 1:
		answer.Fault = "satelle serve is asked without its word"
	case asked.Does == "erase":
		k.refused(asked.Token)
	default:
		token, err := k.Give(ctx, asked.Host, asked.Began)
		if answer.Token = token; err != nil {
			answer.Fault = err.Error()
		}
	}
	if ctx.Err() == nil && !k.hasLeft() {
		json.NewEncoder(conn).Encode(answer)
	}
}

var errNoKeeper = errors.New("no satelle serve keeps a git token")

func AsksServe(ctx context.Context, asked GitAsked) (answer gitAnswer, err error) {
	said := strings.SplitN(os.Getenv(GitAsks), " ", 3)
	if len(said) != 3 {
		return answer, errNoKeeper
	}
	by, _ := strconv.Atoi(said[0])
	asked.Word, asked.Began = said[1], time.Now()
	end := asked.Began.Add(TokenWait + SlowServer)
	for {
		answer, err = asksOnce(ctx, by, said[2], asked, end)
		if err == nil || errors.Is(err, errNoKeeper) {
			return answer, err
		}
		if Wait(ctx, redials); ctx.Err() != nil || time.Now().After(end) {
			return answer, errors.Join(errNoKeeper, ctx.Err())
		}
	}
}

func asksOnce(ctx context.Context, by int, path string, asked GitAsked, end time.Time) (answer gitAnswer, err error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if errors.Is(err, syscall.EAGAIN) {
		return answer, err
	}
	if err != nil {
		return answer, errNoKeeper
	}
	defer conn.Close()
	if !listensAt(conn.(*net.UnixConn), by) {
		return answer, errNoKeeper
	}
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	conn.SetDeadline(end)
	if err := json.NewEncoder(conn).Encode(asked); err != nil {
		return answer, err
	}
	err = json.NewDecoder(conn).Decode(&answer)
	return answer, err
}

func serverToken(ctx context.Context, host string) (string, error) {
	answer, err := AsksServe(ctx, GitAsked{Does: "get", Host: host})
	switch {
	case err != nil && ctx.Err() == nil:
		return (&GitTokens{Life: ctx, Ask: tokenOfServer}).Give(ctx, host, time.Now())
	case err != nil:
		return "", err
	case answer.Fault != "":
		return "", errors.New(answer.Fault)
	}
	return answer.Token, nil
}
