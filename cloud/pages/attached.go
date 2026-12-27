package pages

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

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
	Take             *form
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

func takesFiles(a cloud.Act) bool {
	return replies(a) || a.What == cloud.ActTell || a.What == cloud.ActRequest
}

func (p page) Raises() *form {
	if p.Account == nil || !p.access.May(engine.RightAsk) || !p.applied.TakesRequests() {
		return nil
	}
	f := p.form(cloud.Act{What: cloud.ActRequest})
	f.Seed = rand.Text()
	return &f
}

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

func (a Access) reads(name string, it *engine.Item, file engine.Attached) bool {
	return a.May(engine.RightSee) || a.May(engine.RightFollow) && it.RaisedBy(name) && file.With == engine.WithRequest
}

func onlySent(a cloud.Act) (all []engine.Attached) {
	for _, one := range a.Attachments {
		all = append(all, engine.Attached{Attachment: one, By: a.By})
	}
	return all
}

func (k *kept) mayTakeAway(who engine.Actor, named bool, access Access, sender string) bool {
	return named && (who.Name == sender || access.May(engine.RightChange) && k.applied.May(who, engine.RightChange) == nil)
}

func (p page) attached(a cloud.Act, it *engine.Item, event uint64) (all []attached) {
	came := cameWith(it, event)
	recorded := len(came) != 0
	if !recorded {
		came = onlySent(a)
	}
	for i, c := range came {
		one := attached{Name: c.Name, Size: sized(c.Size), Picture: Picture(c.Type)}
		detach := cloud.DetachOf(a.ID, i+1)
		row, taken := p.away[detach]
		switch {
		case taken:
			one.Away = "taken away by " + row.By + " at " + utc(row.At)
			var notes []string
			if e, settled := p.settled[detach]; settled && e.Operation == cloud.OpRefused {
				notes = append(notes, "The machine that leads the factory refused to record it: "+read(e).Reason+".")
			} else if c.Away == nil && (recorded || event == 0 && (a.Handed || !a.Back)) {
				notes = append(notes, "No machine has recorded it yet.")
			}
			if !row.Gone {
				notes = append(notes, "The store has not deleted its content yet. The server tries again until it is gone.")
			}
			if len(notes) != 0 {
				one.Away += ". " + strings.Join(notes, " ")
			}
		case c.Away != nil:
			one.Away = "taken away by " + c.Away.By + " at " + utc(c.Away.At)
		case p.files && cloud.ActID(a.ID) && p.access.reads(p.person, it, c):
			one.Href = p.address(a.ID) + "/" + AtFiles + "/" + strconv.Itoa(i+1)
			if p.kept.mayTakeAway(p.who, p.named, p.access, c.By) {
				one.Take = &form{Action: one.Href + "/away", Token: p.Account.Form}
			}
		}
		all = append(all, one)
	}
	return all
}

func (p page) Came(e entry) []attached {
	return p.attached(cloud.Act{ID: e.Session}, p.state.Items[e.Subject], e.Sequence)
}

func (h *Pages) away(ctx context.Context, factory string) (map[string]cloud.Detached, error) {
	if !h.site.Files {
		return nil, nil
	}
	rows, err := h.source.Detached(ctx, factory)
	if err != nil {
		return nil, err
	}
	all := map[string]cloud.Detached{}
	for _, d := range rows {
		all[cloud.DetachOf(d.Act, d.N)] = d
	}
	return all, nil
}

func (h *Pages) sentAs(ctx context.Context, k *kept, act string, n int) (about string, found engine.Attached, away bool, err error) {
	if !cloud.ActID(act) {
		return "", found, false, ErrNotFound
	}
	access, e := h.source.Access(ctx, k.id), k.acts[act]
	about = e.Subject
	it := k.state.Items[about]
	came := cameWith(it, e.Sequence)
	if len(came) == 0 && access.May(engine.RightSee) {
		acts, err := h.source.Acts(ctx, k.id, act)
		if err != nil {
			return "", found, false, err
		}
		a, _ := actOf(acts, act)
		about, came = a.About, onlySent(a)
	}
	if n < 1 || n > len(came) || !access.reads(h.who(ctx, k.id), it, came[n-1]) {
		return "", found, false, ErrNotFound
	}
	taken, err := h.away(ctx, k.id)
	if err != nil {
		return "", found, false, err
	}
	found = came[n-1]
	_, away = taken[cloud.DetachOf(act, n)]
	return about, found, away || found.Away != nil, nil
}

func (p page) Enclosed(it *engine.Item) (all []attached) {
	var of uint64
	for _, a := range it.Attached {
		if a.With == engine.WithRequest && a.Event != of {
			of = a.Event
			all = append(all, p.attached(cloud.Act{ID: p.kept.event(it.ID, of).Session}, it, of)...)
		}
	}
	return all
}

func (p page) Exchange(it *engine.Item, all []spoken) []spoken {
	if len(all) != 0 {
		all[0].Came = p.Enclosed(it)
	}
	return all
}

func (h *Pages) Attachment(ctx context.Context, factory, act string, n int) (found ledger.Attachment, err error) {
	_, err = h.read(ctx, factory, anyRight, func(_ Factory, k *kept) (Answer, error) {
		_, one, away, err := h.sentAs(ctx, k, act, n)
		if err == nil && away {
			err = ErrNotFound
		}
		found = one.Attachment
		return Answer{}, err
	})
	return found, err
}

func (h *Pages) takeAway(w http.ResponseWriter, r *http.Request) {
	ctx, factory, act := r.Context(), r.PathValue("factory"), r.PathValue("act")
	n, _ := strconv.Atoi(r.PathValue("n"))
	var one engine.Attached
	var about, to string
	var away bool
	_, err := h.read(ctx, factory, anyRight, func(_ Factory, k *kept) (_ Answer, err error) {
		if about, one, away, err = h.sentAs(ctx, k, act, n); err != nil {
			return Answer{}, err
		}
		if by := h.actors(ctx, k); !k.mayTakeAway(by.person, by.named, h.source.Access(ctx, factory), one.By) {
			return Answer{}, cloud.Refuse(http.StatusForbidden, "Only whoever sent it, or a person with the right change, takes an attachment away. Nothing was deleted.")
		}
		if to = (page{Base: Address(factory)}).address(act); k.state.Items[about] != nil {
			to = sameView(r, Address(factory)+cloud.StoryAt(about))
		}
		return Answer{}, nil
	})
	if err == nil && !away {
		err = h.source.Detach(ctx, factory, cloud.Act{ID: cloud.DetachOf(act, n), What: cloud.ActDetach, About: about, For: one.Event, At: one.Name}, act, n, one.SHA256)
	}
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
