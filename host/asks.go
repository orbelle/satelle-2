package host

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	askingPace = 15 * time.Second
	titleMost  = 255
	leftOut    = "\n(the rest was left out: it is too long)"
)

type otherAsks struct {
	mu   sync.Mutex
	due  map[uint64]time.Time
	keys map[string]heldKey
}

type heldKey struct {
	value string
	read  time.Time
}

func notNamed(factory string) error {
	return engine.Refusal(fmt.Sprintf("factory %q is not named under factories in the %s that is applied, so nothing is sent to it or read from it", factory, configFile))
}

func (f *Factory) AskFactory(ctx context.Context, factory, text string, by engine.Actor) (uint64, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return 0, err
	}
	if _, named := c.Factories[factory]; !named {
		return 0, notNamed(factory)
	}
	mark, err := f.NewID("que")
	if err != nil {
		return 0, err
	}
	q := engine.AskedOther{Factory: factory, Title: titleOf(veil(text)), Text: veil(text)}
	if err := postOf(mark, q.Title, q.Text).Fault(); err != nil {
		return 0, err
	}
	return f.Book.AskFactory(mark, q, by)
}

func (f *Factory) ReadAnswer(number uint64, by engine.Actor) error {
	return f.Book.ReadAnswer(number, by)
}

func titleOf(text string) string {
	line := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, cloud.Story{Text: text}.Named())
	return cutAt(strings.Join(strings.Fields(line), " "), titleMost)
}

func cutAt(text string, most int) string {
	if len(text) <= most {
		return text
	}
	for most > 0 && !utf8.RuneStart(text[most]) {
		most--
	}
	return text[:most]
}

func postOf(mark, title, text string) cloud.Post {
	return cloud.Post{Title: title, Text: text, Kind: cloud.KindQuestion, Mark: mark}
}

func (f *Factory) askAround(ctx context.Context, now time.Time, tell func(string)) error {
	if _, may := f.role.may(); !may || f.ends.Load() {
		return nil
	}
	var open []engine.Asked
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Asks })
	if len(open) == 0 || f.lacks(ctx) != nil {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	j, err := f.joined()
	if err != nil {
		return err
	}
	of := map[string][]engine.Asked{}
	for _, a := range open {
		if _, named := c.Factories[a.Factory]; named && (j == nil || j.Sent >= a.ID) && f.abroad.isDue(a, now) {
			of[a.Factory] = append(of[a.Factory], a)
		}
	}
	var all sync.WaitGroup
	for name, asked := range of {
		all.Go(func() {
			within, cancel := context.WithTimeout(ctx, answering)
			defer cancel()
			for _, a := range asked {
				err := f.askOther(within, c, a, now)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					tell(fmt.Sprintf("question %d to factory %s is tried again: %v", a.ID, name, err))
				}
			}
		})
	}
	all.Wait()
	return nil
}

func (k *otherAsks) isDue(a engine.Asked, now time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return !now.Before(a.Until) && !now.Before(k.due[a.ID])
}

func (k *otherAsks) later(question uint64, at time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.due == nil {
		k.due = map[uint64]time.Time{}
	}
	k.due[question] = at
}

func (f *Factory) askOther(ctx context.Context, c Config, a engine.Asked, now time.Time) error {
	f.abroad.later(a.ID, now.Add(askingPace))
	other := c.Factories[a.Factory]
	server, err := cloud.Origin(other.Address)
	if err != nil {
		return err
	}
	key, err := f.keyFor(ctx, c, other.Secret, now)
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	if err != nil {
		return f.stands(a, engine.Stance{Request: a.Request, State: a.State, Reason: err.Error()})
	}
	name := "factory " + a.Factory
	if a.Request == "" {
		posted, err := client.Post(ctx, name, server, key, postOf(a.Mark, a.Title, a.Text))
		if err == nil && posted.Request == "" {
			err = fmt.Errorf("the answer of %s names no request", name)
		}
		if err != nil {
			return f.notTaken(a, other.Secret, err, now)
		}
		a.Stance = engine.Stance{Request: posted.Request}
		if err := f.stands(a, a.Stance); err != nil {
			return err
		}
	}
	became, err := client.Became(ctx, name, server, key, a.Request)
	if err != nil {
		return f.notTaken(a, other.Secret, err, now)
	}
	var answers []engine.Heard
	for _, m := range became.Messages {
		answers = append(answers, engine.Heard{Text: answerText(m.Text), At: m.At})
	}
	return errors.Join(f.Book.HearAnswers(a.ID, answers, satelle), f.stands(a, engine.Stance{Request: a.Request, State: became.State, Reason: became.Reason}))
}

func answerText(text string) string {
	text = veil(strings.ReplaceAll(text, "\x00", ""))
	if len(text) > cloud.TextMost {
		return cutAt(text, cloud.TextMost-len(leftOut)) + leftOut
	}
	return text
}

func (f *Factory) stands(a engine.Asked, now engine.Stance) error {
	now.Request, now.State, now.Reason = short(now.Request), short(now.State), short(now.Reason)
	return f.Book.AskStands(a.ID, now, satelle)
}

func (f *Factory) notTaken(a engine.Asked, secret string, err error, now time.Time) error {
	var fault cloud.Fault
	if !errors.As(err, &fault) || fault.Status >= http.StatusInternalServerError && fault.Wait == 0 {
		return err
	}
	if fault.Status == http.StatusUnauthorized {
		f.abroad.mu.Lock()
		delete(f.abroad.keys, secret)
		f.abroad.mu.Unlock()
	}
	stands := engine.Stance{Request: a.Request, State: a.State, Reason: fault.Text}
	if fault.Wait != 0 {
		stands.Until = now.Add(fault.Wait).UTC()
	}
	return f.stands(a, stands)
}

func (f *Factory) keyFor(ctx context.Context, c Config, secret string, now time.Time) (string, error) {
	f.abroad.mu.Lock()
	held, ok := f.abroad.keys[secret]
	f.abroad.mu.Unlock()
	if ok && now.Sub(held.read) < secretGood {
		return held.value, nil
	}
	value, err := f.read(ctx, secret, c.Secrets[secret])
	if err != nil {
		return "", err
	}
	f.abroad.mu.Lock()
	defer f.abroad.mu.Unlock()
	if f.abroad.keys == nil {
		f.abroad.keys = map[string]heldKey{}
	}
	f.abroad.keys[secret] = heldKey{value, now}
	return value, nil
}
