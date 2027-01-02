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
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	DoInvite   = "invite"
	DoRole     = "role"
	DoAgain    = "again"
	DoOut      = "out"
	DoWithdraw = "withdraw"
	DoService  = "service"
	DoReader   = "reader"
	DoRekey    = "rekey"
	DoRegister = "register"
	DoKeysOn   = "keys-on"
	DoKeysOff  = "keys-off"

	unrecorded = "not recorded yet"
	unposted   = "not posted yet"
	invited    = "invited"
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

func (people) KeysMost() int { return cloud.KeysUnconfirmed }

func (people) KeyDays() int { return int(cloud.KeyLife.Hours() / 24) }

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
	Mail       bool
	Name       string
	At         string
	Token      string
}

func (m member) Buttons() (all []button) {
	if m.Invitation != 0 {
		if m.Mail {
			all = append(all, button{Text: "Send again", Follows: fmt.Sprintf("A new link that holds for %d days is mailed. The link before it lets nobody in any more.", int(store.InvitationLife.Hours()/24))})
		}
		return append(all, button{Text: "Take back", Follows: "The link lets nobody in any more. To invite them later, make a new one."})
	}
	if len(m.Person.Roles) != 0 {
		all = append(all, button{Text: "Give this role", Follows: "The role holds from their next request."})
	}
	if m.Person.Stays == "" {
		follows := "They can open nothing here from their next request on."
		if m.Person.Service {
			follows = "What it sends is not taken any more."
		}
		if m.Person.Reader {
			follows = "Its key and the pages opened with it end at once."
		}
		all = append(all, button{Text: "Take out", Follows: follows})
	}
	if m.Person.Service && m.Person.Address == "" {
		follows := "The key that it has now ends, and the new one is shown once."
		if m.Person.Reader {
			follows = "The key that it has now and the pages opened with it end at once, and the new key is shown once."
		}
		all = append(all, button{Text: "Replace the key", Follows: follows})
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

func (c people) mailOf(i cloud.Invitation) string {
	state, why := i.State, i.Why
	switch {
	case state == "" && c.Mail:
		return "not mailed"
	case state == engine.MessageBounced:
		state = "came back"
	case state == engine.MessageWaits && c.Mail:
		why = cmp.Or(why, "it is about to be sent")
	}
	if why != "" {
		state += ": " + why
	}
	return state
}

func (c people) May(role string) string { return mayDo(c.Rights[role]) }

func (p page) Sees() bool { return p.access.May(engine.RightSee) }

func (p page) Manages() bool { return p.access.May(engine.RightManage) }

type standsAs struct {
	key, role, may, in, now, mail string

	last cell
	member
}

func (p page) crewOf(c people) (all []standsAs) {
	for _, who := range c.People {
		s := standsAs{key: kindMember + "-" + who.Name, role: held(who), may: c.May(who.Role), in: who.Address, now: mayDo(who.Rights), last: p.age(who.Last), member: member{Person: who, Name: who.Name}}
		if who.Role == "" {
			s.may = s.now
		}
		if s.now == s.may {
			s.now = ""
		}
		if who.Last.IsZero() {
			s.last.Text = unrecorded
		}
		if who.Service {
			s.may, s.now, s.in = mayDo(who.Rights), "", "with a key"
			if who.Address != "" {
				s.in = "by mail from " + who.Address
			}
			if who.Reader {
				s.may += ", and change nothing"
			} else if who.Last.IsZero() {
				s.last.Text = unposted
			}
		}
		all = append(all, s)
	}
	for _, i := range c.Invitations {
		all = append(all, standsAs{key: fmt.Sprintf("%s-%d", kindInvitation, i.ID), role: i.Role, may: c.May(i.Role), in: "by link, until " + utc(i.Expires), last: cell{Text: "not yet"}, mail: c.mailOf(i),
			member: member{Person: cloud.Person{Address: i.Address}, Invitation: i.ID, Mail: c.Mail, Name: i.Name}})
	}
	return all
}

func kindOfService(who cloud.Person) string {
	if who.Reader {
		return "reader"
	}
	return "service"
}

func (p page) People() table {
	t := p.table("members", "Nobody is a member.")
	t.Bare = true
	for _, s := range p.crewOf(p.Content.(people)) {
		role := cell{Chips: []chip{keyed("role", s.role)}}
		r := p.row(cell{}, s.key, viewAt(atMembers, s.key), s.Name)
		if r.Stands = []cell{role}; s.Invitation != 0 {
			r.Title.Tone, r.Title.Text = toneSome, invited
			r.Stands = []cell{stateTag(badge(toneSome, invited)), role}
		}
		r.tag("may", s.may)
		r.tag("access", s.in)
		if r.tag("mail", s.mail); s.Person.Service {
			r.Under = append(r.Under, cell{Chips: []chip{ofKind.chip(kindOfService(s.Person))}})
		}
		if r.Updated = (cell{Text: none}); !s.last.Ago.IsZero() {
			r.Updated = s.last
		} else if s.Invitation == 0 {
			r.tag("last", s.last.Text)
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) showMember(v *item, t thing) bool {
	c := t.list.(people)
	all := p.crewOf(c)
	i := slices.IndexFunc(all, func(s standsAs) bool { return s.key == t.key })
	if i < 0 {
		return false
	}
	s := all[i]
	seen := field{Label: "Last here", Text: s.last.Text, At: s.last.Ago}
	if s.Person.Service {
		v.Fields = []field{{Label: "Kind", Chips: []chip{ofKind.chip(kindOfService(s.Person))}}}
		if !s.Person.Reader {
			seen.Label = "Last posted"
		}
	}
	if s.Invitation != 0 {
		v.Fields, s.in = []field{{Label: "State", Text: invited}}, s.Person.Address+", "+s.in
	}
	v.Title = s.Name
	v.Fields = append(v.Fields, filledIn(field{Label: "Role", Text: s.role}, field{Label: "May", Text: s.may}, field{Label: "Has now", Text: s.now}, field{Label: "Comes in", Text: s.in}, field{Label: "Mail", Text: s.mail}, seen)...)
	s.At, s.Token = c.At, p.Account.Form
	v.Member = &s.member
	return true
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
	h.lists(w, r, "members", "Members", atMembers, c)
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
	name := change.Name
	for _, i := range c.Invitations {
		if change.Do == DoAgain && i.ID == id {
			name = i.Name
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
		if change.Do == DoService || change.Do == DoReader || change.Do == DoRekey {
			c.Key, c.Of = secret, change.Name
			return h.members(w, r, c)
		}
		c.Link = secret
		for _, i := range c.Invitations {
			if i.Name == name {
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
			if c.People[i].Reader {
				s.Text = "Its key and the pages opened with it end at once. It can be added again by this name, and gets another key."
			}
		}
	case change.Do == DoRekey && i >= 0 && c.People[i].Service && c.People[i].Address == "":
		s.Title, s.Says = "Replace the key of "+change.Name+" in", "Replace the key of "+change.Name
		s.Text = "The key that it has now ends at once, and what it posts with that key is refused. The new key is shown once, for you to give to the service."
		if c.People[i].Reader {
			s.Text = "The key that it has now and the pages opened with it end at once. The new key is shown once, for you to give to whoever uses it."
		}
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
