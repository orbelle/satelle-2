package pages

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	FilesField = "attachment"
	AtFiles    = "attachments"
)

func Picture(kind string) bool {
	return slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, kind)
}

type attached struct {
	Name, Size, Href string
	Picture          bool
	Away             string
}

type attach struct{ ID string }

func (attach) Field() string { return FilesField }

func (attach) Most() int { return cloud.AttachmentsMost }

func (attach) Largest() int { return cloud.AttachmentMost }

func (attach) Says() string { return sized(cloud.AttachmentMost) }

func sized(bytes int64) string {
	switch {
	case bytes < 1<<10:
		return fmt.Sprintf("%d bytes", bytes)
	case bytes < 1<<20:
		return fmt.Sprintf("%d KiB", bytes>>10)
	case bytes%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", bytes>>20)
	}
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
}

func takesFiles(a cloud.Act) bool { return replies(a) || a.What == cloud.ActTell }

func (p page) attach(a cloud.Act) *attach {
	if prime, found := cloud.PrimeOf(p.Hosts); !p.files || !found || !prime.Attachments || !takesFiles(a) {
		return nil
	}
	return &attach{a.ID}
}

func cameWith(it *engine.Item, event uint64) (all []engine.Attached) {
	if it == nil || event == 0 {
		return nil
	}
	for _, a := range it.Attached {
		if a.Event == event {
			all = append(all, a)
		}
	}
	return all
}

func (p page) attached(act string, it *engine.Item, event uint64, sent []ledger.Attachment) (all []attached) {
	came := cameWith(it, event)
	if len(came) == 0 {
		for _, a := range sent {
			came = append(came, engine.Attached{Attachment: a})
		}
	}
	for i, a := range came {
		one := attached{Name: a.Name, Size: sized(a.Size), Picture: Picture(a.Type)}
		switch {
		case a.Away != nil:
			one.Away = "taken away by " + a.Away.By + " at " + utc(a.Away.At)
		case p.files && cloud.ActID(act) && p.access.May(engine.RightSee):
			one.Href = p.address(act) + "/" + AtFiles + "/" + strconv.Itoa(i+1)
		}
		all = append(all, one)
	}
	return all
}

func (p page) Came(e entry) []attached {
	return p.attached(e.Session, p.state.Items[e.Subject], e.Sequence, nil)
}

func (h *Pages) Attachment(ctx context.Context, factory, act string, n int) (found ledger.Attachment, err error) {
	if !cloud.ActID(act) {
		return found, ErrNotFound
	}
	_, err = h.read(ctx, factory, engine.RightSee, func(_ Factory, k *kept) (Answer, error) {
		e := k.acts[act]
		came := cameWith(k.state.Items[e.Subject], e.Sequence)
		if len(came) == 0 {
			acts, err := h.source.Acts(ctx, factory, act)
			if err != nil {
				return Answer{}, err
			}
			a, _ := actOf(acts, act)
			for _, one := range a.Attachments {
				came = append(came, engine.Attached{Attachment: one})
			}
		}
		if n < 1 || n > len(came) || came[n-1].Away != nil {
			return Answer{}, ErrNotFound
		}
		found = came[n-1].Attachment
		return Answer{}, nil
	})
	return found, err
}
