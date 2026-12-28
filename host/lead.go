package host

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	leadLock = "lead.lock"
	moving   = 5 * time.Second
)

func (f *Factory) handsOver(tell func(string)) *os.File {
	held, err := f.locks(leadLock, answering)
	if err != nil {
		tell("the log may lack who moved the role of prime, for satelle lead has not ended here: " + err.Error())
	}
	return held
}

func (f *Factory) Lead(ctx context.Context, name string, within time.Duration, by engine.Actor) (called string, err error) {
	j, err := f.joined()
	if err != nil {
		return "", err
	}
	if j == nil {
		return "", errors.New("this factory has not joined a server, so there is no role to move")
	}
	f.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.MayMoveRole(by) })
	if err != nil {
		return "", err
	}
	c, err := f.Config(ctx)
	if err != nil {
		return "", err
	}
	hosts, err := f.askHosts(ctx, j.Server, j.Name)
	if err != nil {
		return "", err
	}
	found := c.called(hosts, name)
	if len(found) != 1 {
		return "", unclear(name, len(found), hosts)
	}
	id := found[0].ID
	called = cloud.NameOf(hosts, id)
	if hosts, err = f.moveRole(ctx, j, hosts, id, by); err != nil {
		return "", err
	}
	return called, f.awaitsPrime(ctx, j, hosts, id, within)
}

func unclear(name string, fit int, hosts []cloud.Host) error {
	var able []string
	for _, h := range hosts {
		if h.Leads() && !h.HandedBack && h.Serves {
			able = append(able, cloud.NameOf(hosts, h.ID))
		}
	}
	can := "no machine can lead now"
	if len(able) != 0 {
		can = "those that can lead are " + strings.Join(able, ", ")
	}
	if fit == 0 {
		return engine.Refusal(fmt.Sprintf("this factory has no machine %s: %s", name, can))
	}
	return engine.Refusal(fmt.Sprintf("more than one machine is called %s: name it as machine NUMBER; %s", name, can))
}

func (f *Factory) moveRole(ctx context.Context, j *joined, hosts []cloud.Host, id int64, by engine.Actor) ([]cloud.Host, error) {
	held, err := f.locks(leadLock, answering)
	if err != nil {
		return nil, fmt.Errorf("the role is being moved here already: %w", err)
	}
	defer held.Close()
	now, err := f.joined()
	if err != nil {
		return nil, err
	}
	if now == nil || now.Term == 0 {
		return nil, errors.New("the serve here has not said under which number it is prime: run satelle update, or start serve again")
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return nil, err
	}
	limited, cancel := context.WithTimeout(ctx, moving)
	defer cancel()
	after, err := s.Lead(limited, j.Name, cloud.Lead{Host: id, Term: now.Term})
	status := client.Status(err)
	switch {
	case status == http.StatusNotFound && !client.Removed(err):
		return nil, errors.New("the server does not know how to move the role to a machine; it needs a newer release")
	case err != nil && (status == 0 || status >= http.StatusInternalServerError):
		return nil, fmt.Errorf("it is not known whether the server took the request, so run satelle lead again: %w", err)
	case err != nil:
		return nil, err
	}
	if err := f.Book.Led(engine.Led{From: cloud.NameOf(hosts, thisOf(hosts).ID), To: cloud.NameOf(hosts, id)}, by); err != nil {
		return nil, fmt.Errorf("the server has taken the request, and the log has no entry of it: %w", err)
	}
	return after, nil
}

func (f *Factory) awaitsPrime(whole context.Context, j *joined, hosts []cloud.Host, id int64, within time.Duration) error {
	ctx, cancel := context.WithTimeout(whole, within)
	defer cancel()
	var fault error
	for {
		prime, named := cloud.PrimeOf(hosts)
		if named && prime.ID == id {
			return nil
		}
		wait(ctx, every)
		now, err := f.askHosts(ctx, j.Server, j.Name)
		switch {
		case whole.Err() != nil:
			return whole.Err()
		case err == nil:
			hosts, fault = now, nil
		case ctx.Err() == nil:
			fault = err
		default:
			who := "no machine"
			if named {
				who = cloud.NameOf(hosts, prime.ID)
			}
			late := fmt.Sprintf("%s did not become prime in %s: ", cloud.NameOf(hosts, id), engine.Duration(within))
			if fault != nil {
				return fmt.Errorf("%s%s was prime when the server last answered, and now: %w", late, who, fault)
			}
			return errors.New(late + who + " is prime")
		}
	}
}
