package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/intake"
	"github.com/orbelle/satelle/v2/server/web"
)

const (
	MaxActionForm = 1 << 20
	WebHost       = "web"
	sectionPrefix = "section:"
)

func actionPage(page string) bool {
	if id, sub, ok := storyPage(page); ok && id != "" && (sub == "revise" || sub == "confirm") {
		return true
	}
	return page == "stories/new" || strings.HasPrefix(page, "requests/") && len(page) > len("requests/")
}

func (p *factoryPages) storyForm(slug string, s *factory.State, b auth.Browser) web.StoryForm {
	sections, shape := intake.Sections(s)
	v := web.StoryForm{Slug: slug, Home: web.FactoryPath(slug), Stories: web.StoriesPath(slug), Action: web.NewStoryPath(slug),
		CSRF: b.CSRF, Step: web.StepForm, Shaped: shape != nil && len(shape.Sections) > 0}
	if s.Policy != nil {
		v.Members = intake.Members(s)
		if len(v.Members) == 1 {
			v.Member = v.Members[0]
		}
	}
	if shape != nil {
		v.Categories, v.RequireCategory = slices.Clone(shape.Categories), shape.RequireCategory
	}
	for _, sec := range sections {
		v.Sections = append(v.Sections, web.SectionInput{Heading: sec.Heading, Name: sectionPrefix + sec.Heading,
			Template: strings.TrimSpace(sec.Template), Required: sec.Required})
	}
	return v
}

func formText(raw string) string { return intake.Normal(raw) }

func fillStoryForm(v *web.StoryForm, form url.Values) {
	v.Title, v.Member, v.Workflow = formText(form.Get("title")), formText(form.Get("member")), formText(form.Get("workflow"))
	v.Tags, v.Category = formText(form.Get("tags")), formText(form.Get("category"))
	v.Park, v.Why = !v.Revise && form.Get("park") != "", formText(form.Get("why"))
	for i := range v.Sections {
		v.Sections[i].Text = formText(form.Get(v.Sections[i].Name))
	}
}

func headings(v web.StoryForm) string {
	var out []string
	for _, sec := range v.Sections {
		out = append(out, sec.Heading)
	}
	return strings.Join(out, ", ")
}

func checkStoryForm(v web.StoryForm, form url.Values) error {
	for key, values := range form {
		heading, ok := strings.CutPrefix(key, sectionPrefix)
		if !ok {
			continue
		}
		if !slices.ContainsFunc(v.Sections, func(sec web.SectionInput) bool { return sec.Heading == heading }) {
			return fmt.Errorf("section %q is not declared by the story shape (declared: %s)", heading, headings(v))
		}
		if len(values) != 1 {
			return fmt.Errorf("section %q is given more than once", heading)
		}
	}
	for _, key := range []string{"title", "member", "workflow", "tags", "category", "park", "why"} {
		if len(form[key]) > 1 {
			return fmt.Errorf("%s is given more than once", key)
		}
	}
	return nil
}

func splitTags(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
}

func storyFile(s *factory.State, v *web.StoryForm) (factory.StoryFile, error) {
	member, err := intake.Member(s, v.Member)
	if err != nil {
		return factory.StoryFile{}, err
	}
	v.Member = member
	texts := make([]intake.Text, 0, len(v.Sections))
	for _, sec := range v.Sections {
		texts = append(texts, intake.Text{Heading: sec.Heading, Text: sec.Text})
	}
	body, err := intake.Compose(texts)
	if err != nil {
		return factory.StoryFile{}, err
	}
	return factory.StoryFile{Title: v.Title, Member: v.Member, Workflow: v.Workflow, Tags: splitTags(v.Tags), Category: v.Category,
		Source: "-", Body: body, Park: v.Park}, nil
}

func mayRaise(s *factory.State, principal string) error {
	pr, ok := s.Authority[principal]
	switch {
	case !ok || !pr.Person:
		return fmt.Errorf("principal %q is not a person: raising a story from the web is a person's act", principal)
	case !slices.Contains(pr.Roles, factory.IntakeRole) && !slices.Contains(pr.Roles, factory.OrchestratorRole):
		return fmt.Errorf("principal %q lacks role intake, which raising a story needs", principal)
	}
	return nil
}

func (p *factoryPages) caller(b auth.Browser, principal string) hub.Caller {
	return hub.Caller{Principal: principal, Origin: factory.Origin{Host: WebHost, Session: b.SessionDigest()},
		Live: func() error { return p.signIn.Live(b, principal) }}
}

func (p *factoryPages) refused(err error) int {
	if errors.Is(err, auth.ErrSessionEnded) {
		p.signIn.Log.Printf("web action refused: %v", err)
		return http.StatusForbidden
	}
	return http.StatusConflict
}

func (p *factoryPages) newStory(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, principal string, b auth.Browser) {
	v := p.storyForm(slug, s, b)
	if r.Method != http.MethodPost {
		if err := mayRaise(s, principal); err != nil {
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		web.NewStory(w, http.StatusOK, v)
		return
	}
	form := r.PostForm
	fillStoryForm(&v, form)
	step := form.Get("step")
	if step == "edit" {
		web.NewStory(w, http.StatusOK, v)
		return
	}
	if step != web.ReviewAction && step != web.ApplyAction {
		http.Error(w, "malformed form: step must be review or apply", http.StatusBadRequest)
		return
	}
	if err := checkStoryForm(v, form); err != nil {
		v.Message = err.Error()
		web.NewStory(w, http.StatusBadRequest, v)
		return
	}
	st, err := storyFile(s, &v)
	if err != nil {
		v.Message = err.Error()
		web.NewStory(w, http.StatusBadRequest, v)
		return
	}
	if step == web.ReviewAction {
		v.Step, v.Body = web.StepConfirm, web.RenderText(st.Body)
		web.NewStory(w, http.StatusOK, v)
		return
	}
	result, err := p.cmd.Local(r.Context(), p.caller(b, principal), hub.Command{Op: "story.new", Story: &st})
	if err != nil {
		v.Message = "refused by the hub: " + err.Error()
		web.NewStory(w, p.refused(err), v)
		return
	}
	p.signIn.Log.Printf("web: %s raised %s", principal, result.ID)
	v.Step, v.ID, v.Href, v.Warning = web.StepDone, result.ID, web.ItemPath(slug, result.ID), result.Warning
	p.outcome(&v)
	web.NewStory(w, http.StatusOK, v)
}

func (p *factoryPages) outcome(v *web.StoryForm) {
	if after, err := p.hub.Current(); err == nil {
		o := intake.Outcome(after, v.ID)
		v.State, v.Station, v.Inbox, v.Revision, v.Findings = o.State, o.Station, o.Inbox, o.Revision, o.Findings
	}
}

func tagsText(tags []string) string { return strings.Join(tags, ", ") }

func (p *factoryPages) reviseForm(slug string, s *factory.State, it *factory.Item, b auth.Browser) web.StoryForm {
	v := p.storyForm(slug, s, b)
	v.Revise, v.ID, v.Href, v.Action = true, it.ID, web.ItemPath(slug, it.ID), web.RevisePath(slug, it.ID)
	st := intake.Current(s, it)
	v.Title, v.Member, v.Workflow, v.Tags, v.Category = st.Title, st.Member, st.Workflow, tagsText(st.Tags), st.Category
	for i := range v.Sections {
		v.Sections[i].Text = intake.SectionText(st, v.Sections[i].Heading)
	}
	return v
}

func (p *factoryPages) inbox(slug string, s *factory.State, id, principal string, b auth.Browser) *web.InboxView {
	it := s.Items[id]
	if !it.InInbox() {
		return nil
	}
	v := &web.InboxView{State: it.InboxState(), Revision: it.InboxRevision()}
	if it.Hold != nil {
		v.Reason = it.Hold.Evidence
	}
	if u := it.Unconfirmed; u != nil {
		v.RaisedBy, v.RaisedAt = u.RaisedBy, u.At
		if pr, ok := s.Authority[principal]; ok && pr.Person && factory.Confirms(pr) {
			v.Confirm = &web.ConfirmForm{Action: web.ConfirmPath(slug, id), CSRF: b.CSRF}
		} else {
			v.ConfirmNote = "Raising never queues a story; confirm does. Confirming this story needs a person with role orchestrator, operator or owner."
		}
	}
	if r := it.Returned; r != nil {
		v.FindingsRevision = r.Revision
		for _, f := range r.Findings {
			where := ""
			if f.Criterion > 0 {
				where = fmt.Sprintf("criterion %d: ", f.Criterion)
			}
			v.Findings = append(v.Findings, fmt.Sprintf("%s (%s): %s%s", f.Gate, f.Mode, where, f.Text))
		}
	}
	for _, r := range intake.Revisions(s, id) {
		v.Revisions = append(v.Revisions, web.RevisionRow{Seq: r.Seq, Number: r.Number, Op: r.Op, At: r.At, Actor: r.Actor, Host: r.Host, Why: r.Why})
	}
	switch err := intake.MayRevise(s, principal); {
	case err != nil:
		v.Message = "Revising this story needs a person with role intake or operator."
	case it.HeldInInbox():
		v.Message = "This story is held in the inbox: its start station's rounds are spent. " + it.Hold.Recovery
	default:
		form := p.reviseForm(slug, s, it, b)
		v.Revise = &form
	}
	return v
}

func (p *factoryPages) revise(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, principal string, b auth.Browser, id string) {
	it := s.Items[id]
	if it == nil || it.Kind != factory.StoryKind {
		http.Error(w, "no story "+id+" in this factory's ledger", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		http.Redirect(w, r, web.ItemPath(slug, id), http.StatusSeeOther)
		return
	}
	v := p.reviseForm(slug, s, it, b)
	form := r.PostForm
	fillStoryForm(&v, form)
	step := form.Get("step")
	if step == "edit" {
		web.NewStory(w, http.StatusOK, v)
		return
	}
	if step != web.ReviewAction && step != web.ApplyAction {
		http.Error(w, "malformed form: step must be review or apply", http.StatusBadRequest)
		return
	}
	if err := checkStoryForm(v, form); err != nil {
		v.Message = err.Error()
		web.NewStory(w, http.StatusBadRequest, v)
		return
	}
	if v.Why == "" {
		v.Message = "say why: every revision records why it was made"
		web.NewStory(w, http.StatusBadRequest, v)
		return
	}
	st, err := storyFile(s, &v)
	if err != nil {
		v.Message = err.Error()
		web.NewStory(w, http.StatusBadRequest, v)
		return
	}
	st.ID = id
	if step == web.ReviewAction {
		v.Step, v.Body = web.StepConfirm, web.RenderText(st.Body)
		web.NewStory(w, http.StatusOK, v)
		return
	}
	result, err := p.cmd.Local(r.Context(), p.caller(b, principal), hub.Command{Op: factory.OpStoryRevise, Item: id, Evidence: v.Why, Story: &st})
	if err != nil {
		v.Message = "refused by the hub: " + err.Error()
		web.NewStory(w, p.refused(err), v)
		return
	}
	p.signIn.Log.Printf("web: %s revised %s", principal, id)
	v.Step, v.Warning = web.StepDone, result.Warning
	p.outcome(&v)
	web.NewStory(w, http.StatusOK, v)
}

func (p *factoryPages) confirm(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, principal string, b auth.Browser, id string) {
	it := s.Items[id]
	if it == nil || it.Kind != factory.StoryKind {
		http.Error(w, "no story "+id+" in this factory's ledger", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		http.Redirect(w, r, web.ItemPath(slug, id), http.StatusSeeOther)
		return
	}
	if _, err := p.cmd.Local(r.Context(), p.caller(b, principal), hub.Command{Op: factory.OpStoryConfirm, Item: id}); err != nil {
		http.Error(w, "refused by the hub: "+err.Error(), p.refused(err))
		return
	}
	p.signIn.Log.Printf("web: %s confirmed %s", principal, id)
	http.Redirect(w, r, web.ItemPath(slug, id), http.StatusSeeOther)
}

func requestForm(slug string, s *factory.State, id, principal string, b auth.Browser) (web.RequestForm, bool) {
	it := s.Items[id]
	if it == nil || it.Kind != factory.RequestKind || it.Andon == nil {
		return web.RequestForm{}, false
	}
	a := it.Andon
	v := web.RequestForm{Slug: slug, Home: web.FactoryPath(slug), Action: web.RequestPath(slug, id), CSRF: b.CSRF, Step: web.StepForm,
		ID: id, Item: a.Item, Kind: a.Kind, Mode: a.Mode, Role: a.Role, Question: a.Question, Why: a.Why, Status: a.Status,
		Policy: a.Policy, Answer: a.Answer, AnsweredBy: a.AnsweredBy}
	if a.Item != "" && s.Items[a.Item] != nil {
		v.ItemHref = web.ItemPath(slug, a.Item)
	}
	for _, o := range a.Options {
		v.Options = append(v.Options, web.Option{ID: o.ID, Label: o.Label, Consequence: o.Consequence})
	}
	pr, ok := s.Authority[principal]
	v.Answerable = ok && pr.Person && slices.Contains(pr.Roles, a.Role) && a.Status == "forwarded" && !it.Done
	switch {
	case a.Status == "answered" || it.Done:
		v.Message = "This request is answered."
	case a.Status != "forwarded":
		v.Message = "This request was settled by its policy and is not waiting for a person."
	case !v.Answerable:
		v.Message = fmt.Sprintf("Answering this request needs a person with role %s.", a.Role)
	}
	return v, true
}

func (p *factoryPages) request(w http.ResponseWriter, r *http.Request, slug string, s *factory.State, principal string, b auth.Browser, id string) {
	v, ok := requestForm(slug, s, id, principal, b)
	if !ok {
		http.Error(w, "no request "+id+" in this factory's ledger", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		web.Request(w, http.StatusOK, v)
		return
	}
	form := r.PostForm
	if len(form["answer"]) > 1 || len(form["receipt"]) > 1 {
		http.Error(w, "malformed form: answer and receipt are given once", http.StatusBadRequest)
		return
	}
	v.Answer, v.Receipt = formText(form.Get("answer")), formText(form.Get("receipt"))
	switch form.Get("step") {
	case web.ReviewAction:
		v.Step, v.Message = web.StepConfirm, ""
		web.Request(w, http.StatusOK, v)
	case web.ApplyAction:
		_, err := p.cmd.Local(r.Context(), p.caller(b, principal), hub.Command{Op: "request.answer", Item: id, Answer: v.Answer, Receipt: v.Receipt})
		if err != nil {
			v.Step, v.Message = web.StepForm, "refused by the hub: "+err.Error()
			web.Request(w, p.refused(err), v)
			return
		}
		p.signIn.Log.Printf("web: %s answered %s", principal, id)
		v.Step, v.Message, v.Status, v.AnsweredBy, v.Answerable = web.StepDone, "", "answered", principal, false
		web.Request(w, http.StatusOK, v)
	default:
		http.Error(w, "malformed form: step must be review or apply", http.StatusBadRequest)
	}
}
