package hub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

var LocalOps = []string{"story.new", factory.OpStoryRevise, factory.OpStoryConfirm, "request.answer", factory.OpStoryTag, factory.OpPrioritySet, factory.OpPriorityClear, factory.OpPark, factory.OpUnpark, factory.OpStoryCancel, factory.OpResume, factory.OpRetry, factory.OpCandidateClose, factory.OpRequestClose}

type Caller struct {
	Principal string
	Origin    factory.Origin
	Live      func() error
	Roles     []string
}

func (h Server) Local(ctx context.Context, by Caller, c Command) (Result, error) {
	if !slices.Contains(LocalOps, c.Op) {
		return Result{}, fmt.Errorf("%s is not a command a page applies (only %s)", c.Op, strings.Join(LocalOps, ", "))
	}
	if by.Live == nil || by.Principal == "" {
		return Result{}, errors.New("a page's command needs a signed-in principal and its live check")
	}
	if target, err := h.Factory.RetiredTo(); err != nil || target != "" {
		return Result{}, errors.New("local writer retired or unavailable")
	}
	f := *h.Factory
	f.Guard = func(current *factory.State) error {
		if err := by.Live(); err != nil {
			return err
		}
		if err := requirePerson(current.Authority, by.Principal); err != nil {
			return err
		}
		return requireOneOf(current.Authority, by.Principal, by.Roles, c.Op)
	}
	c.Origin, c.Expected = by.Origin, ""
	if c.Story != nil {
		st := *c.Story
		st.DeriveSections()
		c.Story = &st
	}
	result, err := c.Apply(f, by.Principal)
	if err != nil {
		return result, err
	}
	if placesStory(c.Op) && result.Item != nil && result.Item.Station != "" && h.Intake != nil {
		if err := h.Intake(ctx, h.Factory, result.ID); errors.Is(err, blobstore.ErrUnavailable) {
			result.Warning = ErrBlobStore.Error()
		} else if err != nil {
			result.Warning = err.Error()
		}
	}
	_, _ = h.watch().latest()
	return result, nil
}

func requireOneOf(a kernel.Authority, principal string, roles []string, op string) error {
	if len(roles) == 0 || slices.ContainsFunc(a[principal].Roles, func(r string) bool { return slices.Contains(roles, r) }) {
		return nil
	}
	return fmt.Errorf("principal %q lacks role %s, which %s needs", principal, strings.Join(roles, " or "), op)
}

var ErrNotPerson = errors.New("a page acts only as a person principal")

func requirePerson(a kernel.Authority, principal string) error {
	p, ok := a[principal]
	switch {
	case !ok:
		return errors.New("unknown principal")
	case !p.Person:
		return fmt.Errorf("principal %q is an agent: %w", principal, ErrNotPerson)
	}
	return nil
}
