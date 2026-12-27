package pages

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	stateWaits   = "waits"
	stateRefused = "refused"
	stateBack    = "back"
	stateMade    = "made"
	statePerson  = "person"
	stateStands  = "stands"

	again = "2"
)

var errNoPage = cloud.Refuse(http.StatusForbidden, "No page moves, cancels or holds a story. Write to the orchestrator on the page of the story, or do it at a terminal.")

var errNotWhole = cloud.Refuse(http.StatusBadRequest, "This form does not say what is asked, or what it was made for. Open the page again.")

type form struct {
	cloud.Act
	Seed   string
	Action string
	Token  string
	Attach *attach
}

type sent struct {
	cloud.Act
	Href   string
	State  string
	Why    string
	Item   string
	Reply  string
	Chose  string
	Asks   string
	Beyond bool
	Takes  *form
	Came   []attached

	Begun   string
	BegunAt time.Time
}

func (s sent) Since() time.Time {
	if s.Back && !s.BackAt.IsZero() {
		return s.BackAt
	}
	return s.Made
}

func (s sent) Says() string {
	switch s.What {
	case cloud.ActMove:
		return "move to " + s.To
	case cloud.ActAnswer:
		return "answer " + s.Answer
	case cloud.ActReply:
		return s.Reply
	case cloud.ActTakeBack:
		if s.For == 0 {
			return "take back an answer"
		}
		return fmt.Sprintf("take back answer %d", s.For)
	case cloud.ActNew:
		return strings.TrimSpace("new story " + s.Name())
	case cloud.ActRequest:
		return strings.TrimSpace("new request " + s.Name())
	case cloud.ActChange:
		return "change of the story"
	case cloud.ActHandIn:
		if s.Code != nil {
			return "hand in " + engine.Code(*s.Code).String()
		}
	case cloud.ActRemote:
		return remoteAct(s.Act)
	case cloud.ActSchedule:
		return scheduleAct(s.Act)
	case cloud.ActSetting:
		return settingAct(s.Act)
	case cloud.ActHold:
		return "hold"
	case cloud.ActUnhold:
		return "take off hold"
	case cloud.ActContributor:
		if s.To == cloud.ContributorOut {
			return strings.TrimSpace("take out contributor " + s.At)
		}
		return strings.TrimSpace("add contributor " + s.At)
	case cloud.ActTalk:
		return "word to the agent"
	case cloud.ActWording:
		return "change of " + s.To + " in the drafts"
	case cloud.ActRaise:
		return "raise " + s.To + " from the drafts"
	case cloud.ActTell:
		return "message to the orchestrator"
	case cloud.ActTake:
		return "take up " + strings.Join(s.Items, ", ")
	case cloud.ActMessage:
		return "message to whoever asked"
	}
	return s.What + " " + s.About
}

func (s sent) Undoes() string {
	if replies(s.Act) {
		return "The question is open again, and the work does not go on until it is answered."
	}
	return "It is then not carried out."
}

func (f form) Follows() string {
	switch {
	case f.What == cloud.ActStart:
		return "The queue starts now with the stories that wait in it."
	case f.What == cloud.ActDecline:
		return "The request ends, and whoever asked reads the reason."
	case f.What == cloud.ActSchedule && f.To == cloud.ScheduleHold:
		return "A task that goes on is not ended. None is made after it until the schedule is taken off hold."
	case f.What == cloud.ActSchedule && f.To == cloud.ScheduleUnhold:
		return "Tasks are made again from the next time on, and none for the times that passed."
	case f.What == cloud.ActSchedule:
		return "Its task is made now, also while the schedule is on hold."
	case f.What == cloud.ActSetting && strings.HasPrefix(f.About, cloud.AboutRemote("")):
		return "It holds within a minute. A remote that is off starts no machine, and each that it has is stopped once it has no work."
	case f.What == cloud.ActSetting:
		return "It holds within a minute, and what runs goes on."
	}
	return ""
}

func remoteAct(a cloud.Act) string {
	if a.About == cloud.Remotes {
		return "switch remotes " + a.To
	}
	return a.To + " remote " + a.About
}

func (f form) Says() string {
	return capital(sent{Act: f.Act}.Says())
}

func capital(text string) string { return strings.ToUpper(text[:1]) + text[1:] }

func (s sent) Name() string {
	if s.Story == nil {
		return ""
	}
	if s.What == cloud.ActRequest {
		return s.Story.Named()
	}
	return s.Story.Title
}

func (p page) of(about string) (found []cloud.Act) {
	for _, a := range p.acts {
		if a.About == about {
			found = append(found, a)
		}
	}
	return found
}

func (p page) form(a cloud.Act) form {
	last := ""
	if of := p.of(a.About); len(of) != 0 {
		last = of[len(of)-1].ID
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{p.who.Name, a.What, a.About, a.To + a.At, strconv.FormatUint(a.For, 10), last}, "\x00")))
	a.ID = "act_" + hex.EncodeToString(sum[:16])
	return form{Act: a, Action: p.address(a.ID), Token: p.Account.Form, Attach: p.attach(a)}
}

func (p page) Known(id string) bool { return p.state.Items[id] != nil }

func (p page) Awaits(id string) string { return engine.Awaits(p.applied, p.state, time.Now(), id) }

func (page) Means(r engine.Raised) string { return cloud.Means(r.Kind, r.Host) }

func (p page) address(act string) string { return p.Base + viewAt(atActs, act) }

func (p page) starts(l line, by engine.Actor) bool {
	return p.applied.May(by, engine.RightChange) == nil && engine.MayStart(p.applied, l.due, by)
}

func (p page) Starts(l line) []form {
	if !p.named || !p.starts(l, p.who) {
		return nil
	}
	return []form{p.form(cloud.Act{What: cloud.ActStart, About: l.Queue})}
}

func (p page) Sent(about string) (shown []sent) {
	of := slices.DeleteFunc(p.of(about), func(a cloud.Act) bool {
		return a.What == cloud.ActTakeBack && a.To != "" || a.What == cloud.ActTell || slices.Contains(talkActs, a.What)
	})
	for i, a := range of {
		if s := p.sent(a); s.State == stateWaits || s.State == statePerson || s.Takes != nil || i == len(of)-1 {
			shown = append(shown, s)
		}
	}
	return shown
}

func (p page) Asked() sent {
	asked, _ := p.Content.(asked)
	a, _ := actOf(p.acts, asked.id)
	s := p.sent(a)
	if a.What != cloud.ActReply && s.State == stateWaits && !a.Back && p.Account != nil && p.kept.mayTakeBack(a, p.who) == nil {
		s.Takes = p.back(a)
	}
	return s
}

func (p page) Subject(s sent) []field {
	if it := p.state.Items[s.About]; it != nil {
		return p.categorised(it)
	}
	return nil
}

func actOf(acts []cloud.Act, id string) (cloud.Act, bool) {
	i := slices.IndexFunc(acts, func(a cloud.Act) bool { return a.ID == id })
	if i < 0 {
		return cloud.Act{}, false
	}
	return acts[i], true
}

func (p page) back(a cloud.Act) *form {
	return &form{Action: p.address(a.ID) + "/back", Token: p.Account.Form}
}

func (p page) sent(a cloud.Act) sent {
	s := sent{Act: a, Href: p.address(a.ID), State: stateWaits}
	e, settled := p.settled[a.ID]
	switch left := p.left(a); {
	case a.Waiting() && a.Back:
		s.State = stateBack
	case a.Waiting() && left != nil:
		s.State, s.Why = stateRefused, left.Error()
	case a.Waiting():
		s.State = statePerson
	case settled && e.Operation == cloud.OpRefused:
		s.State, s.Why = stateRefused, read(e).Reason
	case settled && e.Operation == cloud.OpTakenBack, !settled && a.Back && !a.Handed:
		s.State = stateBack
	case settled:
		s.State = stateMade
	default:
		s.Beyond = !slices.ContainsFunc(p.Hosts, func(h cloud.Host) bool { return h.Prime })
	}
	if settled && p.Known(e.Subject) {
		s.Item = e.Subject
	}
	s.Came = p.attached(a, p.state.Items[e.Subject], e.Sequence)
	if a.What == cloud.ActReply {
		p.answers(&s, e.Sequence)
		p.reply(&s, e.Sequence)
	}
	return s
}

func (p page) reply(s *sent, answer uint64) {
	it := p.state.Items[s.About]
	back, asked := actOf(p.acts, cloud.BackOf(s.ID))
	if asked {
		s.BackBy = back.By
	}
	g, given := givenAt(it, answer)
	switch {
	case s.State == stateWaits && s.Back:
		s.State = stateBack
	case s.State == stateWaits && asked:
		s.Back, s.BackAt = true, back.Made
	case s.State != stateMade || !given:
	case g.BackBy != "":
		s.State, s.BackBy = stateBack, g.BackBy
	case g.Over != "" && asked:
		s.State = stateStands
		s.Why = "it is too late to take it back: " + g.Over + " at " + utc(g.OverAt)
		s.Begun, s.BegunAt = g.Over, g.OverAt
	case g.Over != "":
		s.Begun, s.BegunAt = g.Over, g.OverAt
	case asked && p.settled[back.ID].Operation == cloud.OpRefused:
		s.State, s.Why = stateStands, "it could not be taken back: "+read(p.settled[back.ID]).Reason
	case asked:
		s.State, s.Back, s.BackAt = stateWaits, true, back.Made
	}
	if p.named && p.kept.recallable(p.acts, s.Act) && p.kept.mayTakeBack(s.Act, p.who) == nil {
		s.Takes = p.back(s.Act)
	}
}

func (k *kept) recallable(acts []cloud.Act, a cloud.Act) bool {
	it := k.state.Items[a.About]
	if _, asked := actOf(acts, cloud.BackOf(a.ID)); asked || it == nil || a.Waiting() || a.Back {
		return false
	}
	e, settled := k.acts[a.ID]
	switch {
	case a.What == cloud.ActReply && settled:
		g, given := givenAt(it, e.Sequence)
		return given && g.Over == "" && g.BackBy == ""
	case a.What == cloud.ActReply:
		return k.asking(it, a.For) != nil
	}
	return a.What == cloud.ActAnswer && !settled && slices.Contains(k.questions(it), a.For)
}

func givenAt(it *engine.Item, answer uint64) (g engine.GivenAnswer, given bool) {
	if it == nil {
		return g, false
	}
	i := slices.IndexFunc(it.Given, func(g engine.GivenAnswer) bool { return g.Event == answer })
	if i < 0 {
		return g, false
	}
	return it.Given[i], true
}

func (k *kept) mayTakeBack(a cloud.Act, who engine.Actor) error {
	it := k.state.Items[a.About]
	if g, given := givenAt(it, k.acts[a.ID].Sequence); given {
		return k.applied.MayTakeBack(who, it, g)
	}
	if open := k.asking(it, a.For); open != nil {
		return k.applied.MayReply(who, it, open)
	}
	if it != nil && a.What == cloud.ActAnswer && !a.Waiting() {
		return k.applied.MayLead(who, it)
	}
	return nil
}

func (p page) answers(s *sent, settled uint64) {
	var first engine.Replied
	var at uint64
	open, q := p.kept.asking(p.state.Items[s.About], s.For), p.kept.facts.questions[s.For]
	if open == nil || q != nil && q.at != 0 {
		first, at = p.kept.replied(s.About, s.For)
	}
	if open != nil && first.Call.Title == "" {
		first.Call = open.Call
	}
	own := engine.Replied{Call: first.Call, Answer: s.Answer}
	s.Asks, s.Chose = first.Call.Title, strings.TrimPrefix(first.Call.Title+": "+own.Says(), ": ")
	s.Reply = strings.TrimSuffix(fmt.Sprintf("answer action %d, %s", s.For, first.Call.Title), ", ") + ": " + own.Says()
	if s.State != stateRefused || at == 0 || at > settled {
		return
	}
	s.Why = first.By + " answered it first: " + first.Says()
	if first.Note != "" {
		s.Why += ", with the note: " + first.Note
	}
}

func (p page) left(a cloud.Act) error {
	it := p.state.Items[a.About]
	switch {
	case it == nil:
	case a.What == cloud.ActMove && it.EnteredBy != a.For:
		return it.Left()
	case a.What == cloud.ActAnswer && !slices.ContainsFunc(slices.Collect(maps.Values(it.Open)), func(open engine.Attempt) bool { return open.Event() == a.For }):
		return cmp.Or(it.AnsweredFirst("", a.For), it.Left())
	}
	return nil
}

func (p page) Confirms(s sent) []form {
	if s.What == cloud.ActMove {
		return nil
	}
	return p.proposed(s)
}

func (p page) Rejects(s sent) []form {
	if s.What != cloud.ActMove {
		return nil
	}
	return p.proposed(s)
}

func (p page) proposed(s sent) []form {
	if !p.works(p.state.Items[s.About]) || s.State != statePerson {
		return nil
	}
	return []form{{Act: s.Act, Action: s.Href, Token: p.Account.Form, Attach: p.attach(s.Act)}}
}

func later(acts []cloud.Act, head uint64) bool {
	return slices.ContainsFunc(acts, func(a cloud.Act) bool { return a.Event > head })
}

type asked struct{ id string }

func (a asked) about() []string { return withBack(a.id) }

func withBack(act string) []string { return []string{act, cloud.BackOf(act)} }

func act(_ *kept, r *http.Request) (string, any, bool) {
	id := r.PathValue("act")
	return "An act", asked{id}, cloud.ActID(id)
}

func posted(r *http.Request) (cloud.Act, error) {
	entered, err := strconv.ParseUint(r.PostFormValue("for"), 10, 63)
	if err != nil {
		entered = 0
	}
	a := cloud.Act{ID: r.PathValue("act"), What: r.PostFormValue("what"), About: r.PostFormValue("about"), To: r.PostFormValue("to"),
		At: r.PostFormValue("at"), For: entered, Answer: cmp.Or(r.PostFormValue("answer"), r.PostFormValue("option")), Reason: strings.TrimSpace(r.PostFormValue("reason"))}
	switch {
	case a.What == cloud.ActTalk:
		a.Reason = plainLines(a.Reason)
	case a.What == cloud.ActWording:
		a.Story = postedDraft(r)
	case a.What == cloud.ActSetting:
		a.Settings = postedSettings(r)
		switch {
		case len(a.Settings) == 0:
			return a, cloud.Refuse(http.StatusBadRequest, "Nothing is changed. Go back and enter a value, or choose one to take back.")
		case a.Reason == "":
			return a, cloud.Refuse(http.StatusBadRequest, "A change of a setting needs a reason. Go back and say why.")
		}
	case a.What == cloud.ActTake:
		a.Items = r.PostForm["item"]
		a.Story = &cloud.Story{Title: strings.TrimSpace(r.PostFormValue("title")), Text: strings.TrimSpace(r.PostFormValue("text"))}
		if len(a.Items) == 0 {
			return a, cloud.Refuse(http.StatusBadRequest, "No request is chosen. Go back and choose at least one.")
		}
	case a.What == cloud.ActRequest:
		a.Story = &cloud.Story{Text: plainLines(r.PostFormValue("text"))}
		if strings.TrimSpace(a.Story.Text) == "" {
			return a, cloud.Refuse(http.StatusBadRequest, "A request needs words. Go back and write what you want.")
		}
	case a.What == cloud.ActDecline && a.Reason == "":
		return a, cloud.Refuse(http.StatusBadRequest, "A request is declined with a reason, which whoever asked reads. Go back and say why.")
	}
	if !a.Whole() {
		return a, errNotWhole
	}
	return a, nil
}

func (h *Pages) change(do func(ctx context.Context, factory string, r *http.Request) (home bool, err error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		home := false
		f, err := h.find(r.Context(), r.PathValue("factory"), anyRight)
		if err == nil {
			home, err = do(r.Context(), f.ID, r)
		}
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		if slices.Contains(talkActs, r.PostFormValue("what")) {
			http.Redirect(w, r, Address(f.ID)+cloud.StoryAt(r.PostFormValue("about"))+atTalk, http.StatusSeeOther)
			return
		}
		act, sees := r.PathValue("act"), h.source.Access(r.Context(), f.ID).May(engine.RightSee)
		if sees && r.PostFormValue("what") == cloud.ActTell {
			http.Redirect(w, r, sameView(r, Address(f.ID)+cloud.StoryAt(r.PostFormValue("about")))+atMessages, http.StatusSeeOther)
			return
		}
		if sees && r.PostFormValue("what") == cloud.ActSchedule {
			path, err := h.taskOf(r.Context(), f.ID, r.PostFormValue("about"))
			if err != nil {
				path = Address(f.ID) + atTasks
			}
			http.Redirect(w, r, sameView(r, path), http.StatusSeeOther)
			return
		}
		if sees && r.PostFormValue("what") == cloud.ActDecline {
			http.Redirect(w, r, Address(f.ID)+atProcess, http.StatusSeeOther)
			return
		}
		if row := r.PostFormValue("row"); sees && r.PostFormValue("what") == cloud.ActSetting && row != "" {
			http.Redirect(w, r, sameView(r, Address(f.ID)+viewAt(atMachines, row)), http.StatusSeeOther)
			return
		}
		if home && sees {
			h.remember(w, f.ID, append([]string{unseen + act}, without(sentBy(r), act)...))
			http.Redirect(w, r, Address(f.ID)+atNow, http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, page{Base: Address(f.ID)}.address(act), http.StatusSeeOther)
	}
}

func (h *Pages) send(ctx context.Context, factory string, r *http.Request) (home bool, err error) {
	if slices.Contains([]string{cloud.ActMove, cloud.ActHold, cloud.ActUnhold}, r.PostFormValue("what")) {
		return false, errNoPage
	}
	a, err := posted(r)
	if err != nil {
		return false, err
	}
	if a.Attachments = h.source.Files(ctx); len(a.Attachments) != 0 && (!takesFiles(a) || !a.Whole()) {
		return false, errNotWhole
	}
	if a.What == cloud.ActRequest {
		if a.ID, err = seeded(r.PostFormValue("seed"), a); err != nil {
			return false, err
		}
		r.SetPathValue("act", a.ID)
	}
	if err := h.judge(ctx, factory, a); err != nil {
		return false, err
	}
	if slices.Contains([]string{cloud.ActTell, cloud.ActContributor, cloud.ActSetting}, a.What) {
		if err := h.names(ctx, factory); err != nil {
			return false, err
		}
	}
	if len(a.Attachments) != 0 {
		hosts, err := h.source.Hosts(ctx, factory)
		if err != nil {
			return false, err
		}
		if prime, found := cloud.PrimeOf(hosts); !found || !prime.Attachments {
			return false, cloud.ErrNoFiles
		}
		if err := h.source.Keep(ctx, factory); err != nil {
			return false, err
		}
	}
	return homeward(a.What), h.source.Send(ctx, factory, a)
}

func seeded(seed string, a cloud.Act) (string, error) {
	if seed == "" {
		return "", errNotWhole
	}
	data, err := json.Marshal([]any{seed, a})
	sum := sha256.Sum256(data)
	return "act_" + hex.EncodeToString(sum[:16]), err
}

func notNamed(by actors) error {
	return cloud.Refuse(http.StatusForbidden, "%s is not one of the people of this factory.", by.person.Name)
}

func (h *Pages) names(ctx context.Context, factory string) error {
	_, err := h.read(ctx, factory, anyRight, func(_ Factory, k *kept) (Answer, error) {
		if by := h.actors(ctx, k); !by.named {
			return Answer{}, notNamed(by)
		}
		return Answer{}, nil
	})
	return err
}

func (h *Pages) takeBack(ctx context.Context, factory string, r *http.Request) (home bool, err error) {
	id := r.PathValue("act")
	access, who := h.source.Access(ctx, factory), h.who(ctx, factory)
	_, err = h.read(ctx, factory, anyRight, func(_ Factory, k *kept) (Answer, error) {
		acts, err := h.source.Acts(ctx, factory, id)
		if err != nil {
			return Answer{}, err
		}
		a, _ := actOf(acts, id)
		home = replies(a)
		reply := a.What == cloud.ActReply
		answers := reply && access.May(engine.RightSee) && access.May(engine.RightAnswer)
		by := h.actors(ctx, k)
		proposed := a.Waiting() && by.works(k, k.state.Items[a.About])
		if !access.May(engine.RightChange) && !answers && !ownAct(a, who) && !proposed {
			return Answer{}, ErrNotFound
		}
		if !home {
			return Answer{}, nil
		}
		if reply && !by.named {
			return Answer{}, notNamed(by)
		}
		if err := k.mayTakeBack(a, by.person); err != nil {
			return Answer{}, cloud.Refuse(http.StatusForbidden, "This answer cannot be taken back by you: %s.", err)
		}
		return Answer{}, nil
	})
	if err != nil {
		return false, err
	}
	return home, h.source.TakeBack(ctx, factory, id)
}
