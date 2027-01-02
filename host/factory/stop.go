package factory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	StopCommand = "may-stop"
	Goal        = "The goal of each session is that its story comes to its end, and only the status of Satelle says that it did."

	stopName  = "stop"
	stopLook  = 10 * time.Second
	stopRow   = 300
	stopMost  = 8000
	toldKept  = 30 * 24 * time.Hour
	ToldFiles = "told"
)

type Remains func(ctx context.Context, session string) ([]engine.Remaining, error)

func MayStop(ctx context.Context, in io.Reader, out io.Writer, by *Opener) error {
	dir, err := projectDir()
	if err != nil {
		return letGo(err)
	}
	root, err := Find(dir)
	if errors.As(err, new(NotInFactory)) {
		return nil
	}
	if err != nil {
		return letGo(err)
	}
	if program := AgentAround(); program != "" {
		if _, _, held := Hooked[program].holding(stopName); !held {
			return nil
		}
	}
	f := &Factory{Root: root}
	inside, _, _, err := f.Inside()
	if err != nil {
		return letGo(err)
	}
	if inside != "" {
		return nil
	}
	return f.HoldsBack(ctx, in, out, stopLook, func(ctx context.Context, session string) ([]engine.Remaining, error) {
		by.Ends = ctx
		f, err := Read(root, by)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		p, err := f.Presence()
		if err != nil {
			return nil, err
		}
		return f.Book.Remains(engine.Actor{Session: session}, p)
	})
}

func letGo(err error) error {
	return fmt.Errorf("what is left cannot be told, and the session is let go: %s", strings.ReplaceAll(strings.TrimSpace(err.Error()), "\n", "; "))
}

func (f *Factory) HoldsBack(ctx context.Context, in io.Reader, out io.Writer, limit time.Duration, look Remains) error {
	var said struct {
		Session string `json:"session_id"`
	}
	if err := json.NewDecoder(in).Decode(&said); err != nil {
		return letGo(fmt.Errorf("the call cannot be read: %w", err))
	}
	session := SessionNamed(said.Session)
	if session == "" {
		return letGo(errors.New("the call names no session"))
	}
	left, err := lookWithin(ctx, limit, session, look)
	if err != nil {
		return letGo(err)
	}
	fresh, err := f.tellsOnce(session, left)
	if err != nil {
		return letGo(err)
	}
	if !fresh {
		return nil
	}
	return json.NewEncoder(out).Encode(map[string]string{"decision": "block", "reason": whyHeld(left)})
}

func lookWithin(ctx context.Context, limit time.Duration, session string, look Remains) ([]engine.Remaining, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	type found struct {
		left []engine.Remaining
		err  error
	}
	done := make(chan found, 1)
	go func() {
		left, err := look(ctx, session)
		done <- found{left, err}
	}()
	select {
	case of := <-done:
		return of.left, of.err
	case <-ctx.Done():
		return nil, fmt.Errorf("the look at the factory did not end within %s", limit)
	}
}

func (f *Factory) tellsOnce(session string, left []engine.Remaining) (fresh bool, err error) {
	dir := f.Runtime(ToldFiles)
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, file := range files {
		if info, err := file.Info(); err == nil && time.Since(info.ModTime()) > toldKept {
			os.Remove(filepath.Join(dir, file.Name()))
		}
	}
	path := filepath.Join(dir, session+".json")
	var told, now []string
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &told)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("%s cannot be read: remove it: %w", path, err)
	}
	for _, r := range left {
		now = append(now, r.Keys...)
	}
	if len(told)+len(now) == 0 {
		return false, nil
	}
	if data, err = json.Marshal(now); err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err == nil {
		err = WriteSynced(path, data)
	}
	return slices.ContainsFunc(now, func(key string) bool { return !slices.Contains(told, key) }), err
}

func whyHeld(left []engine.Remaining) string {
	head := fmt.Sprintf("This session is held back once, because what it took or leads has not ended. Left: %d\n", len(left))
	end := "\n" + Goal + " When it stops again, it is let go."
	room := stopMost - utf8.RuneCountInString(head+end) - stopRow
	shown := 0
	for _, r := range left {
		row := strings.Join(strings.Fields(Veil(strings.TrimSpace(r.Item+" "+r.Step)+": "+r.Says)), " ")
		if long := []rune(strings.TrimPrefix(row, ": ")); len(long) > stopRow-3 {
			row = string(long[:stopRow-4]) + "…"
		} else {
			row = string(long)
		}
		row = "- " + row + "\n"
		if room -= utf8.RuneCountInString(row); room < 0 {
			break
		}
		head += row
		shown++
	}
	if shown < len(left) {
		head += fmt.Sprintf("and %d more: satelle status\n", len(left)-shown)
	}
	return head + end
}
