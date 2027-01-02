package factory_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestWhatAHostHasIsLookedAtAgainWhenItWasFoundWantingAndForgottenWhenItFails(t *testing.T) {
	a := factory.Able{Found: map[string]factory.Found{}, Items: 1}
	looks := 0
	look := func(err error) func() error { return func() error { looks++; return err } }
	a.Learn("one", time.Hour, 0, look(fmt.Errorf("no")))
	if o := a.Offer(nil); o.Lacks["one"] != "no" || len(o.Has) != 0 {
		t.Errorf("%+v", o)
	}
	a.Learn("one", time.Hour, 0, look(nil))
	a.Learn("one", time.Hour, 0, look(nil))
	if o := a.Offer(nil); looks != 2 || !slices.Equal(o.Has, []string{"one"}) || len(o.Lacks) != 0 {
		t.Errorf("after %d looks %+v", looks, o)
	}
	a.Forget("one")
	if o := a.Offer(nil); len(o.Has) != 0 {
		t.Errorf("an old answer is given: %+v", o)
	}
	a.Learn("one", time.Hour, 0, func() error {
		a.Fails("one", fmt.Errorf("gone since"))
		return nil
	})
	if o := a.Offer(nil); o.Lacks["one"] != "gone since" {
		t.Errorf("a look that began before the failure counts: %+v", o)
	}
	hosttest.Ages(&a, "one")
	a.Learn("one", time.Hour, 0, look(nil))
	if o := a.Offer(nil); !slices.Equal(o.Has, []string{"one"}) || len(o.Lacks) != 0 {
		t.Errorf("the next look does not count: %+v", o)
	}
}
