package machine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blob"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	large = 64 << 20
	small = 1 << 20

	quiet    = 20 * time.Second
	patience = 10 * time.Second
	nothing  = ":\n\n"
	notice   = "data: {}\n\n"
)

type Notices interface {
	Told() <-chan struct{}
	Close()
}

type Held interface {
	Who(ctx context.Context, token string) (store.Machine, error)
	Check(ctx context.Context, secret string) (factory string, head cloud.Head, err error)
	Join(ctx context.Context, who store.Machine, factory string, first ledger.Event, does string) (cloud.Head, error)
	Head(ctx context.Context, who store.Machine, factory string) (cloud.Head, error)
	Add(ctx context.Context, who store.Machine, factory string, term uint64, events []ledger.Event) (cloud.Head, error)
	Events(ctx context.Context, who store.Machine, factory string, after uint64) ([]ledger.Event, error)
	Hosts(ctx context.Context, who store.Machine, factory string) ([]cloud.Host, error)
	Ask(ctx context.Context, who store.Machine, factory string, q *query.Question) (query.Said, error)
	Beat(ctx context.Context, who store.Machine, factory string, b cloud.Beat) (cloud.Naming, error)
	Listen(ctx context.Context, token string, who store.Machine, factory string) (Notices, error)
	Order(ctx context.Context, who store.Machine, factory string, o cloud.Order) (cloud.Answer, error)
	Command(ctx context.Context, who store.Machine, factory string, c cloud.Command) (cloud.Answer, error)
	Commanded(ctx context.Context, who store.Machine, factory, id string) (cloud.Answer, error)
	Withdraw(ctx context.Context, who store.Machine, factory, id string) (cloud.Answer, error)
	HandBack(ctx context.Context, who store.Machine, factory string) ([]cloud.Host, error)
	Lead(ctx context.Context, who store.Machine, factory string, l cloud.Lead) ([]cloud.Host, error)
	Sessions(ctx context.Context, who store.Machine, factory, after string) (cloud.SessionList, error)
	Content(ctx context.Context, who store.Machine, factory, sum string) (key string, err error)
}

type stored struct{ *store.Hub }

func (s stored) Listen(ctx context.Context, token string, who store.Machine, factory string) (Notices, error) {
	return s.Hub.Listen(ctx, token, who, factory)
}

func may(who store.Machine, factory string) error {
	if who.Only != "" && factory != who.Only {
		return cloud.Refuse(http.StatusForbidden, "this machine is signed in with a key for the factory %s only", who.Only)
	}
	return nil
}

func check(w http.ResponseWriter, r *http.Request, held Held, pattern, secret string) error {
	factory, head, err := held.Check(r.Context(), secret)
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusUnauthorized, "this check is not signed in")
	}
	if err != nil {
		return err
	}
	if pattern != "GET "+cloud.HeadPath || r.URL.Query().Get("factory") != factory {
		return cloud.Refuse(http.StatusForbidden, "a check may only ask for the head of its own factory")
	}
	service.Write(w, http.StatusOK, head)
	return nil
}

type calls struct{ *http.ServeMux }

func (c calls) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	service.Mark(r.Context(), service.KindMachine)
	c.ServeMux.ServeHTTP(w, r)
}

func New(s *service.Service, held *store.Hub, contents *blob.Store) http.Handler {
	return Over(s, stored{held}, contents)
}

func Over(s *service.Service, held Held, contents *blob.Store) http.Handler {
	mux := http.NewServeMux()
	signed := func(pattern string, do func(w http.ResponseWriter, r *http.Request, who store.Machine) error) {
		mux.Handle(pattern, s.Machine(func(w http.ResponseWriter, r *http.Request) error {
			if secret, is := strings.CutPrefix(service.Bearer(r), cloud.CheckMark); is {
				return check(w, r, held, pattern, secret)
			}
			who, err := held.Who(r.Context(), service.Bearer(r))
			if errors.Is(err, cloud.ErrNotFound) {
				return cloud.Refuse(http.StatusUnauthorized, "this machine is not signed in")
			}
			if err != nil {
				return err
			}
			err = do(w, r, who)
			var other store.Mismatch
			switch {
			case errors.Is(err, cloud.ErrNotFound):
				return cloud.Refuse(http.StatusNotFound, "no such factory has joined")
			case errors.As(err, &other):
				return cloud.Refuse(http.StatusConflict, "%s", other)
			case errors.Is(err, store.ErrNotPrime):
				return cloud.Refuse(http.StatusPreconditionFailed, "%v", err)
			case errors.Is(err, store.ErrPerson):
				return cloud.Refuse(http.StatusForbidden, "%v", err)
			}
			return err
		}))
	}
	on := func(pattern string, do func(w http.ResponseWriter, r *http.Request, who store.Machine) (any, error)) {
		signed(pattern, func(w http.ResponseWriter, r *http.Request, who store.Machine) error {
			answer, err := do(w, r, who)
			if err == nil {
				service.Write(w, http.StatusOK, answer)
			}
			return err
		})
	}
	mux.Handle("/", s.Machine(func(http.ResponseWriter, *http.Request) error {
		return cloud.Refuse(http.StatusNotFound, "the hub has nothing here")
	}))
	on("POST "+cloud.FactoriesPath, func(w http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
		var asked cloud.Join
		if err := service.Read(w, r, large, &asked); err != nil {
			return nil, err
		}
		if asked.Name == "" || len(asked.Name) > 255 || strings.ContainsFunc(asked.Name, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return nil, cloud.Refuse(http.StatusBadRequest, "the factory has no name that can be shown")
		}
		if err := may(who, asked.Name); err != nil {
			return nil, err
		}
		return held.Join(r.Context(), who, asked.Name, asked.First, asked.Does)
	})
	of := func(pattern string, do func(w http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error)) {
		on(pattern, func(w http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
			factory := r.URL.Query().Get("factory")
			if err := may(who, factory); err != nil {
				return nil, err
			}
			return do(w, r, who, factory)
		})
	}
	of("GET "+cloud.HeadPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		return held.Head(r.Context(), who, factory)
	})
	of("POST "+cloud.EventsPath, func(w http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		var events []ledger.Event
		if err := service.Read(w, r, large, &events); err != nil {
			return nil, err
		}
		term, err := strconv.ParseUint(cmp.Or(r.URL.Query().Get("term"), "0"), 10, 63)
		if err != nil {
			return nil, cloud.Refuse(http.StatusBadRequest, "the number of the prime cannot be read")
		}
		return held.Add(r.Context(), who, factory, term, events)
	})
	of("GET "+cloud.EventsPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		after, err := strconv.ParseUint(cmp.Or(r.URL.Query().Get("after"), "0"), 10, 63)
		if err != nil {
			return nil, cloud.Refuse(http.StatusBadRequest, "the number of the event cannot be read")
		}
		return held.Events(r.Context(), who, factory, after)
	})
	of("GET "+cloud.HostsPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		return held.Hosts(r.Context(), who, factory)
	})
	of("GET "+cloud.SessionsPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		return held.Sessions(r.Context(), who, factory, r.URL.Query().Get("after"))
	})
	signed("POST "+cloud.QueryPath, func(w http.ResponseWriter, r *http.Request, who store.Machine) error {
		factory := r.URL.Query().Get("factory")
		if err := may(who, factory); err != nil {
			return err
		}
		var asked json.RawMessage
		if err := service.Read(w, r, small, &asked); err != nil {
			return err
		}
		q, err := query.ReadAsked(asked)
		if err != nil {
			return cloud.Refuse(http.StatusBadRequest, "%v", err)
		}
		said, err := held.Ask(r.Context(), who, factory, q)
		if err != nil {
			return err
		}
		text, err := said.JSON()
		if err == nil {
			service.WriteText(w, http.StatusOK, text)
		}
		return err
	})
	texts := make(chan []byte, 4)
	signed("POST "+cloud.PrimePath, func(w http.ResponseWriter, r *http.Request, who store.Machine) error {
		factory := r.URL.Query().Get("factory")
		if err := may(who, factory); err != nil {
			return err
		}
		var b cloud.Beat
		if err := service.Read(w, r, small, &b); err != nil {
			return err
		}
		b.AnswerAttachments = b.AnswerAttachments && contents != nil
		n, err := held.Beat(r.Context(), who, factory, b)
		if err != nil {
			return err
		}
		var text []byte
		select {
		case text = <-texts:
		default:
		}
		if text, err = n.Append(text[:0]); err != nil {
			return err
		}
		service.WriteText(w, http.StatusOK, text)
		select {
		case texts <- text:
		default:
		}
		return nil
	})
	signed("GET "+cloud.NoticesPath, func(w http.ResponseWriter, r *http.Request, who store.Machine) error {
		factory := r.URL.Query().Get("factory")
		if err := may(who, factory); err != nil {
			return err
		}
		n, err := held.Listen(r.Context(), service.Bearer(r), who, factory)
		if err != nil {
			return err
		}
		defer n.Close()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		out := http.NewResponseController(w)
		defer out.SetWriteDeadline(time.Time{})
		silent := time.NewTicker(quiet)
		defer silent.Stop()
		for text := nothing; ; {
			out.SetWriteDeadline(time.Now().Add(patience))
			if _, err := io.WriteString(w, text); err != nil || out.Flush() != nil {
				return nil
			}
			select {
			case <-r.Context().Done():
				return nil
			case _, more := <-n.Told():
				if !more {
					return nil
				}
				text = notice
				silent.Reset(quiet)
			case <-silent.C:
				text = nothing
			}
		}
	})
	of("POST "+cloud.OrdersPath, func(w http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		var o cloud.Order
		if err := service.Read(w, r, small, &o); err != nil {
			return nil, err
		}
		if o.ID == "" {
			return nil, cloud.Refuse(http.StatusBadRequest, "the order has no ID")
		}
		return held.Order(r.Context(), who, factory, o)
	})
	of("POST "+cloud.CommandsPath, func(w http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		var c cloud.Command
		if err := service.Read(w, r, small, &c); err != nil {
			return nil, err
		}
		if c.ID == "" || c.Act == "" {
			return nil, cloud.Refuse(http.StatusBadRequest, "the command has no ID or no act")
		}
		return held.Command(r.Context(), who, factory, c)
	})
	of("GET "+cloud.CommandsPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		return held.Commanded(r.Context(), who, factory, r.URL.Query().Get("id"))
	})
	of("DELETE "+cloud.CommandsPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		return held.Withdraw(r.Context(), who, factory, r.URL.Query().Get("id"))
	})
	of("POST "+cloud.HandBackPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		return held.HandBack(r.Context(), who, factory)
	})
	of("POST "+cloud.LeadPath, func(w http.ResponseWriter, r *http.Request, who store.Machine, factory string) (any, error) {
		var l cloud.Lead
		if err := service.Read(w, r, small, &l); err != nil {
			return nil, err
		}
		return held.Lead(r.Context(), who, factory, l)
	})
	if contents != nil {
		signed("GET "+cloud.AttachmentsPath+"{sum}", func(w http.ResponseWriter, r *http.Request, who store.Machine) error {
			factory, sum := r.URL.Query().Get("factory"), r.PathValue("sum")
			if err := may(who, factory); err != nil {
				return err
			}
			key, err := held.Content(r.Context(), who, factory, sum)
			if err != nil {
				return err
			}
			content, size, err := contents.Get(r.Context(), key)
			if errors.Is(err, blob.ErrNotFound) {
				return store.ErrNoContent
			}
			if err != nil {
				return err
			}
			defer content.Close()
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
			w.Header().Set("Cache-Control", "no-store")
			if _, err := io.Copy(w, content); err != nil {
				s.Log.Printf("content for a machine broke off: %v", err)
				service.Fail(r.Context(), err)
			}
			return nil
		})
	}
	return calls{mux}
}
