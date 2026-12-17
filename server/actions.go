package server

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/web"
)

const (
	MaxActionForm = 1 << 20
	WebHost       = "web"
	sectionPrefix = "section:"
	roundTripEnd  = "Satelle round trip end"
)

func actionPage(page string) bool {
	return page == "stories/new" || strings.HasPrefix(page, "requests/") && len(page) > len("requests/")
}

func storySections(s *factory.State) ([]kernel.Section, *kernel.Shape) {
	shape, _ := s.Policy.Shape(factory.StoryKind)
	if shape == nil || len(shape.Sections) == 0 {
		return []kernel.Section{{Heading: "Intent"}, {Heading: "Acceptance"}}, shape
	}
	return shape.Sections, shape
}

func (p *factoryPages) storyForm(slug string, s *factory.State, b auth.Browser) web.StoryForm {
	sections, shape := storySections(s)
	v := web.StoryForm{Slug: slug, Home: web.FactoryPath(slug), Stories: web.StoriesPath(slug), Action: web.NewStoryPath(slug),
		CSRF: b.CSRF, Step: web.StepForm, Shaped: shape != nil && len(shape.Sections) > 0}
	if s.Policy != nil {
		v.Members = slices.Sorted(maps.Keys(s.Policy.Members))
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

func formText(raw string) string {
	return strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
}

func fillStoryForm(v *web.StoryForm, form url.Values) {
	v.Title, v.Member, v.Workflow = formText(form.Get("title")), formText(form.Get("member")), formText(form.Get("workflow"))
	v.Tags, v.Category = formText(form.Get("tags")), formText(form.Get("category"))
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
	for _, key := range []string{"title", "member", "workflow", "tags", "category"} {
		if len(form[key]) > 1 {
			return fmt.Errorf("%s is given more than once", key)
		}
	}
	return nil
}

func derived(body string) map[string]string {
	st := factory.StoryFile{Body: body}
	st.DeriveSections()
	return st.Sections
}

func composeBody(v web.StoryForm) (string, error) {
	var parts []string
	want := map[string]string{}
	for _, sec := range v.Sections {
		if sec.Text == "" {
			continue
		}
		part := "## " + sec.Heading + "\n\n" + sec.Text
		field := kernel.SectionField(sec.Heading)
		alone := derived(part + "\n\n## " + roundTripEnd + "\n\nend")
		if len(alone) != 2 || alone[field] != sec.Text || alone[kernel.SectionField(roundTripEnd)] != "end" {
			return "", fmt.Errorf("section %q holds a ## heading outside a fence or an unclosed ``` or ~~~ fence: it would not read back as written", sec.Heading)
		}
		parts = append(parts, part)
		want[field] = sec.Text
	}
	body := strings.Join(parts, "\n\n")
	got := derived(body)
	for _, sec := range v.Sections {
		field := kernel.SectionField(sec.Heading)
		if sec.Text != "" && got[field] != want[field] {
			return "", fmt.Errorf("section %q would not read back as written: a ## heading outside a fence or an unclosed fence", sec.Heading)
		}
	}
	if len(got) != len(want) {
		return "", errors.New("the story's sections would not read back as written: a ## heading outside a fence or an unclosed fence")
	}
	return body, nil
}

func splitTags(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
}

func storyFile(s *factory.State, v *web.StoryForm) (factory.StoryFile, error) {
	if s.Policy != nil {
		switch {
		case v.Member == "" && len(v.Members) == 1:
			v.Member = v.Members[0]
		case v.Member == "":
			return factory.StoryFile{}, fmt.Errorf("choose a member: the applied policy declares %s", strings.Join(v.Members, ", "))
		case !slices.Contains(v.Members, v.Member):
			return factory.StoryFile{}, fmt.Errorf("member %q is not declared in the applied policy (members: %s)", v.Member, strings.Join(v.Members, ", "))
		}
	}
	body, err := composeBody(*v)
	if err != nil {
		return factory.StoryFile{}, err
	}
	st := factory.StoryFile{Title: v.Title, Member: v.Member, Workflow: v.Workflow, Tags: splitTags(v.Tags), Category: v.Category,
		Source: "-", Body: body}
	if st.Member == "" {
		st.Member = "self"
	}
	return st, nil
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
	if after, err := p.hub.Current(); err == nil {
		v.State, v.Station, v.Findings = raisedOutcome(after, result.ID)
	}
	web.NewStory(w, http.StatusOK, v)
}

func raisedOutcome(s *factory.State, id string) (string, string, []string) {
	it, err := frame.ItemOf(s, id, time.Now(), nil)
	if err != nil {
		return "", "", nil
	}
	var findings []string
	if raw := s.Items[id]; raw != nil && raw.Returned != nil {
		for _, f := range raw.Returned.Findings {
			findings = append(findings, fmt.Sprintf("%s (%s): %s", f.Gate, f.Mode, f.Text))
		}
	}
	gates := slices.Clone(it.Gates)
	gates = append(gates, it.Unpresented...)
	for _, pr := range it.Presentations {
		gates = append(gates, pr.Gates...)
	}
	seen := map[uint64]bool{}
	for _, g := range gates {
		if seen[g.Seq] {
			continue
		}
		seen[g.Seq] = true
		for _, f := range g.Findings {
			line := fmt.Sprintf("%s (%s, %s): %s", g.Gate, g.Mode, g.Result, f.Text)
			if !slices.Contains(findings, line) {
				findings = append(findings, line)
			}
		}
	}
	return it.State, it.Station, findings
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
