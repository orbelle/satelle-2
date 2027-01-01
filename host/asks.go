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
	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	AskingPace = 15 * time.Second
	titleMost  = 255
	leftOut    = "\n(the rest was left out: it is too long)"
)

type otherAsks struct {
	mu   sync.Mutex
	Due  map[uint64]time.Time
	keys map[string]heldKey
}

type heldKey struct {
	value string
	read  time.Time
}

func notNamed(made string) error {
	return engine.Refusal(fmt.Sprintf("factory %q is not named under factories in the %s that is applied, so nothing is sent to it or read from it", made, factory.ConfigFile))
}

func (f *Factory) AskFactory(ctx context.Context, made, text string, by engine.Actor) (uint64, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return 0, err
	}
	if _, named := c.Factories[made]; !named {
		return 0, notNamed(made)
	}
	mark, err := f.NewID("que")
	if err != nil {
		return 0, err
	}
	q := engine.AskedOther{Factory: made, Title: titleOf(factory.Veil(text)), Text: factory.Veil(text)}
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

func (f *Factory) AskAround(ctx context.Context, now time.Time, tell func(string)) error {
	if _, may := f.Role.May(); !may || f.Ends.Load() {
		return nil
	}
	var open []engine.Asked
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Asks })
	if len(open) == 0 || f.Lacks(ctx) != nil {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	j, err := f.Membership()
	if err != nil {
		return err
	}
	of := map[string][]engine.Asked{}
	for _, a := range open {
		if _, named := c.Factories[a.Factory]; named && (j == nil || j.Sent >= a.ID) && f.Abroad.isDue(a, now) {
			of[a.Factory] = append(of[a.Factory], a)
		}
	}
	var all sync.WaitGroup
	for name, asked := range of {
		all.Go(func() {
			within, cancel := context.WithTimeout(ctx, factory.Answering)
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
	return !now.Before(a.Until) && !now.Before(k.Due[a.ID])
}

func (k *otherAsks) later(question uint64, at time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.Due == nil {
		k.Due = map[uint64]time.Time{}
	}
	k.Due[question] = at
}

func (f *Factory) askOther(ctx context.Context, c factory.Config, a engine.Asked, now time.Time) error {
	f.Abroad.later(a.ID, now.Add(AskingPace))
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
	return errors.Join(f.Book.HearAnswers(a.ID, answers, factory.Satelle), f.stands(a, engine.Stance{Request: a.Request, State: became.State, Reason: became.Reason}))
}

func answerText(text string) string {
	text = factory.Veil(strings.ReplaceAll(text, "\x00", ""))
	if len(text) > cloud.TextMost {
		return cutAt(text, cloud.TextMost-len(leftOut)) + leftOut
	}
	return text
}

func (f *Factory) stands(a engine.Asked, now engine.Stance) error {
	now.Request, now.State, now.Reason = factory.Short(now.Request), factory.Short(now.State), factory.Short(now.Reason)
	return f.Book.AskStands(a.ID, now, factory.Satelle)
}

func (f *Factory) notTaken(a engine.Asked, secret string, err error, now time.Time) error {
	var fault cloud.Fault
	if !errors.As(err, &fault) || fault.Status >= http.StatusInternalServerError && fault.Wait == 0 {
		return err
	}
	if fault.Status == http.StatusUnauthorized {
		f.Abroad.mu.Lock()
		delete(f.Abroad.keys, secret)
		f.Abroad.mu.Unlock()
	}
	stands := engine.Stance{Request: a.Request, State: a.State, Reason: fault.Text}
	if fault.Wait != 0 {
		stands.Until = now.Add(fault.Wait).UTC()
	}
	return f.stands(a, stands)
}

func (f *Factory) keyFor(ctx context.Context, c factory.Config, secret string, now time.Time) (string, error) {
	f.Abroad.mu.Lock()
	held, ok := f.Abroad.keys[secret]
	f.Abroad.mu.Unlock()
	if ok && now.Sub(held.read) < factory.SecretGood {
		return held.value, nil
	}
	value, err := f.Read(ctx, secret, c.Secrets[secret])
	if err != nil {
		return "", err
	}
	f.Abroad.mu.Lock()
	defer f.Abroad.mu.Unlock()
	if f.Abroad.keys == nil {
		f.Abroad.keys = map[string]heldKey{}
	}
	f.Abroad.keys[secret] = heldKey{value, now}
	return value, nil
}
