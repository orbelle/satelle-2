package pages

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	DoInvite   = "invite"
	DoRole     = "role"
	DoOut      = "out"
	DoWithdraw = "withdraw"
	DoService  = "service"
	DoRekey    = "rekey"
	DoRegister = "register"

	unrecorded = "not recorded yet"
	unposted   = "not posted yet"
)

type people struct {
	cloud.Crew
	At   string
	Link string
	Key  string
	Of   string
	Made cloud.Invitation
	Sure *sure

	Sender string
}

func (c people) here() string { return c.At }

func (c people) MailPage() string { return strings.TrimSuffix(c.At, atMembers) + "mail" }

type sure struct {
	cloud.CrewChange
	Title string
	Text  string
	Says  string
}

type member struct {
	Person     cloud.Person
	Invitation int64
	Name       string
	At         string
	Token      string
}

func (m member) Buttons() (all []button) {
	if m.Invitation != 0 {
		return []button{{Text: "Take back", Follows: "The link lets nobody in any more. To invite them later, make a new one."}}
	}
	if len(m.Person.Roles) != 0 {
		all = append(all, button{Text: "Give this role", Follows: "The role holds from their next request."})
	}
	if m.Person.Stays == "" {
		follows := "They can open nothing here from their next request on."
		if m.Person.Service {
			follows = "What it sends is not taken any more."
		}
		all = append(all, button{Text: "Take out", Follows: follows})
	}
	if m.Person.Service && m.Person.Address == "" {
		all = append(all, button{Text: "Replace the key", Follows: "The key that it has now ends, and the new one is shown once."})
	}
	return all
}

func mayDo(rights []string) string {
	var all []string
	for _, of := range []struct{ right, within, says string }{
		{engine.RightAsk, engine.RightChange, "raise requests"},
		{engine.RightFollow, engine.RightSee, "follow their own requests"},
		{engine.RightSee, "", "see everything of the factory"},
		{engine.RightContribute, engine.RightChange, "change the stories they contribute to"},
		{engine.RightChange, "", "change stories and run the work"},
		{engine.RightAnswer, "", "answer what needs a person"},
		{engine.RightManage, "", "manage the settings and the members"},
	} {
		if slices.Contains(rights, of.right) && !slices.Contains(rights, of.within) {
			all = append(all, of.says)
		}
	}
	return cmp.Or(strings.Join(all, ", "), "nothing")
}

func held(p cloud.Person) string {
	if !p.Service && slices.Contains(p.Rights, engine.RightManage) {
		return cmp.Or(p.Role, "every right")
	}
	return cmp.Or(p.Role, "no role")
}

func (c people) May(role string) string { return mayDo(c.Rights[role]) }

func (p page) Sees() bool { return p.access.May(engine.RightSee) }

func (p page) Manages() bool { return p.access.May(engine.RightManage) }

func (p page) People() table {
	c := p.Content.(people)
	t := p.table("members", "Nobody is a member.", "Name", "Role", "May", "Comes in", "Last here")
	t.Class = "people"
	add := func(r row, role, may, in string, last cell, now string, m member) {
		last.Class = "updated"
		enters, seen := cell{Class: "in", Text: in}, field{Label: "Last here", Text: last.Text, At: last.Ago}
		var kind []chip
		if m.Person.Service {
			kind = []chip{ofKind.chip("service")}
			enters.Text, enters.Chips, seen.Label = in+" ", kind, "Last posted"
			if !last.Ago.IsZero() {
				last.Text = "posted "
			}
		}
		r.Cells = append(r.Cells, cell{Class: "role", Text: role, Label: "role"}, cell{Class: "may", Text: may}, enters, last)
		if r.Open {
			if kind != nil {
				r.Fields = append(r.Fields, field{Label: "Kind", Chips: kind})
			}
			r.Fields = append(r.Fields, field{Label: "May", Text: may})
			if now != "" {
				r.Fields = append(r.Fields, field{Label: "Has now", Text: now})
			}
			if m.Invitation != 0 {
				in = m.Person.Address + ", " + in
			}
			r.Fields = append(r.Fields, field{Label: "Comes in", Text: in}, seen)
			m.At, m.Token = c.At, p.Account.Form
			r.Member = &m
		}
		t.Rows = append(t.Rows, r)
	}
	for _, who := range c.People {
		may, now, last := c.May(who.Role), mayDo(who.Rights), p.age(who.Last)
		if who.Role == "" {
			may = now
		}
		if now == may {
			now = ""
		}
		in := who.Address
		if who.Last.IsZero() {
			last.Text = unrecorded
		}
		if who.Service {
			may, now, in = mayDo(who.Rights), "", "with a key"
			if who.Address != "" {
				in = "by mail from " + who.Address
			}
			if who.Last.IsZero() {
				last.Text = unposted
			}
		}
		add(p.row("member-"+who.Name, who.Name), held(who), may, in, last, now, member{Person: who, Name: who.Name})
	}
	for _, i := range c.Invitations {
		r := p.row(fmt.Sprintf("invitation-%d", i.ID), i.Name)
		r.Cells[0].Tone, r.Cells[0].Text, r.Cells[0].Badge, r.Cells[0].Label = toneSome, "invited", &chip{Class: toneSome, Text: "invited"}, "state"
		add(r, i.Role, c.May(i.Role), "by link, until "+utc(i.Expires), cell{Text: "not yet"}, "", member{Person: cloud.Person{Address: i.Address}, Invitation: i.ID, Name: i.Name})
	}
	return t
}

func (h *Pages) managed(do func(w http.ResponseWriter, r *http.Request, c people) error) http.HandlerFunc {
	return h.manages(func(w http.ResponseWriter, r *http.Request) (err error) {
		factory := r.PathValue("factory")
		c := people{At: Address(factory) + atMembers}
		if c.Crew, err = h.source.Crew(r.Context(), factory); err != nil {
			return err
		}
		if id, bad := strconv.ParseInt(r.URL.Query().Get("mail"), 10, 64); bad == nil {
			if c.Sender, err = h.source.HeldSender(r.Context(), factory, id); err != nil && !errors.Is(err, cloud.ErrNotFound) {
				return err
			}
		}
		return do(w, r, c)
	})
}

func (h *Pages) manages(do func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		err := cloud.ErrNotFound
		if h.source.Access(r.Context(), r.PathValue("factory")).May(engine.RightManage) {
			err = do(w, r)
		}
		if errors.Is(err, cloud.ErrNotFound) {
			err = ErrNotFound
		}
		if err != nil {
			h.site.Fault(w, r, err)
		}
	}
}

func (h *Pages) members(w http.ResponseWriter, r *http.Request, c people) error {
	h.shows(w, r, "members", "Members", c)
	return nil
}

func (h *Pages) changeMembers(w http.ResponseWriter, r *http.Request, c people) error {
	factory := r.PathValue("factory")
	id, _ := strconv.ParseInt(r.PostFormValue("invitation"), 10, 64)
	change := cloud.CrewChange{Do: r.PostFormValue("do"), Name: strings.TrimSpace(r.PostFormValue("name")), Role: r.PostFormValue("role"), Address: strings.TrimSpace(r.PostFormValue("address")), Invitation: id}
	if r.PostFormValue("sure") != "yes" {
		if c.Sure = c.asks(change); c.Sure != nil {
			return h.members(w, r, c)
		}
	}
	secret, err := h.source.ChangeCrew(r.Context(), factory, change)
	if err != nil {
		return err
	}
	if secret != "" {
		if c.Crew, err = h.source.Crew(r.Context(), factory); err != nil {
			return err
		}
		if change.Do == DoService || change.Do == DoRekey {
			c.Key, c.Of = secret, change.Name
			return h.members(w, r, c)
		}
		c.Link = secret
		for _, i := range c.Invitations {
			if i.Name == change.Name {
				c.Made = i
			}
		}
		return h.members(w, r, c)
	}
	to := c.At
	if change.Name == h.source.Access(r.Context(), factory).Name {
		to = Root
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
	return nil
}

func (c people) asks(change cloud.CrewChange) *sure {
	s := &sure{CrewChange: change}
	i := slices.IndexFunc(c.People, func(p cloud.Person) bool { return p.Name == change.Name })
	manages := slices.Contains(c.Rights[change.Role], engine.RightManage)
	const all = "They could then invite people, change the role of everybody and take everybody out, you too."
	switch {
	case change.Do == DoOut && i >= 0 && c.People[i].Stays == "":
		s.Title, s.Says = "Take "+change.Name+" out of", "Take "+change.Name+" out"
		s.Text = "They can open nothing here any more, from their next request on. To come back they need a new invitation."
		if c.People[i].Service {
			s.Text = "Its key ends at once, and what it posts from then on is refused. It can be added again by this name, and gets another key."
			if c.People[i].Address != "" {
				s.Text = "Mail from its address is held from then on. It can be registered again by this name."
			}
		}
	case change.Do == DoRekey && i >= 0 && c.People[i].Service && c.People[i].Address == "":
		s.Title, s.Says = "Replace the key of "+change.Name+" in", "Replace the key of "+change.Name
		s.Text = "The key that it has now ends at once, and what it posts with that key is refused. The new key is shown once, for you to give to the service."
	case change.Do == DoRole && manages && i >= 0 && !c.People[i].Service:
		s.Title, s.Says, s.Text = "Let "+change.Name+" manage", "Give "+change.Name+" the role "+change.Role, all
	case change.Do == DoInvite && manages:
		s.Title, s.Says, s.Text = "Invite "+change.Name+" to manage", "Invite "+change.Name+" as "+change.Role, all
	default:
		return nil
	}
	return s
}

func (h *Pages) front(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		factory := r.PathValue("factory")
		if h.source.Access(r.Context(), factory).onlyManages() {
			http.Redirect(w, r, Address(factory)+atMembers, http.StatusFound)
			return
		}
		next(w, r)
	}
}

func (a Access) onlyManages() bool {
	return a.May(engine.RightManage) && !a.May(engine.RightSee) && !a.May(engine.RightFollow)
}
