package web

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/github"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/staff"
)

const atGitHub = "github"

func (w *web) githubConnected(out http.ResponseWriter, r *http.Request, s session) error {
	q := r.URL.Query()
	factory, ok := s.began(atGitHub, q.Get("state"))
	if !ok {
		return cloud.Refuse(http.StatusBadRequest, "This was not started in this browser. Open the page GitHub of the factory, and choose the installation there.")
	}
	if !s.In(factory).May(staff.Manage) {
		return errNoPage
	}
	if q.Get("code") == "" {
		return cloud.Refuse(http.StatusBadRequest, "GitHub did not say who you are there, and nothing was changed.")
	}
	reached, err := w.GitHub.Reached(r.Context(), q.Get("code"), w.Base+cloud.GitHubConnectedPath)
	if err != nil {
		w.Log.Printf("no installation was offered: %v", err)
		service.Fail(r.Context(), err)
		return cloud.Refuse(http.StatusBadGateway, "GitHub did not say which installations you reach. Choose the installation again.")
	}
	if err := w.store.GitHub().Offer(r.Context(), s.ID, factory, s.secret, reached); err != nil {
		return err
	}
	to := pages.GitHubAt(factory)
	if len(reached) == 0 {
		to += "?none=1"
	}
	http.Redirect(out, r, to, http.StatusSeeOther)
	return nil
}

func (w *web) issues(out http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(http.MaxBytesReader(out, r.Body, written))
	if errors.As(err, new(*http.MaxBytesError)) {
		return cloud.Refuse(http.StatusRequestEntityTooLarge, "the event is larger than %d bytes", written)
	}
	if err != nil {
		return cloud.Refuse(http.StatusBadRequest, "the event cannot be read")
	}
	if !w.GitHub.Signed(r.Header, body) {
		return cloud.Refuse(http.StatusUnauthorized, "this is not signed by GitHub")
	}
	if r.Header.Get("X-GitHub-Event") == "issues" {
		i, err := github.ReadIssue(body)
		if err != nil {
			return cloud.Refuse(http.StatusBadRequest, "the event is not the JSON of an issue")
		}
		sum := sha256.Sum256(body)
		if err := w.labelled(r.Context(), "act_"+hex.EncodeToString(sum[:16]), i); err != nil {
			return err
		}
	}
	out.WriteHeader(http.StatusNoContent)
	return nil
}

func (w *web) labelled(ctx context.Context, act string, i github.Issue) error {
	if i.Action != "labeled" || !i.Open || i.PullRequest {
		return nil
	}
	label, found, err := w.store.GitHub().Labelled(ctx, i.Installation, i.Repository.ID)
	if err != nil || !found || !strings.EqualFold(label, i.Label) {
		return err
	}
	may, err := w.GitHub.Writes(ctx, i.Installation, i.Repository.Name, i.Sender)
	if err != nil {
		w.Log.Printf("a labelled issue was not taken over: %v", err)
		service.Fail(ctx, err)
		return cloud.Refuse(http.StatusBadGateway, "GitHub did not say what the account that put the label on may do, and nothing was kept")
	}
	if !may {
		return nil
	}
	story := cloud.Story{Title: i.Title, Text: i.Text, Source: cloud.GitHub, SourceName: i.Writer, Link: i.Address}
	if strings.TrimSpace(story.Text) == "" {
		story.Text = story.Title
	}
	return w.store.GitHub().Raise(ctx, i.Installation, i.Repository.ID, cloud.Act{ID: act, What: cloud.ActIssue, Story: &story})
}

func (w *web) ofMachine(out http.ResponseWriter, r *http.Request, asked any) (who store.Holder, err error) {
	who, err = w.store.Holder(r.Context(), service.Bearer(r))
	if errors.Is(err, cloud.ErrNotFound) {
		return who, cloud.Refuse(http.StatusUnauthorized, "this machine is not signed in")
	}
	if err != nil {
		return who, err
	}
	return who, service.Read(out, r, small, asked)
}

func (w *web) gitToken(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.AskGitToken
	who, err := w.ofMachine(out, r, &asked)
	if err != nil {
		return err
	}
	l, err := w.store.GitHub().Connected(r.Context(), who, asked.Factory)
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusNotFound, "no such factory has joined")
	}
	if err != nil {
		return err
	}
	if w.GitHub == nil {
		return cloud.Refuse(http.StatusConflict, "the factory %s is not connected to GitHub, for this server has no GitHub App", asked.Factory)
	}
	if l.Installation == 0 {
		return cloud.Refuse(http.StatusConflict, "the factory %s is not connected to GitHub: its page GitHub connects it", asked.Factory)
	}
	now, err := w.GitHub.Look(r.Context(), l.Installation)
	if err != nil {
		w.Log.Printf("an installation was not read: %v", err)
		service.Fail(r.Context(), err)
		return cloud.Refuse(http.StatusBadGateway, "GitHub does not answer now, and gave no token")
	}
	if now.Gone {
		return cloud.Refuse(http.StatusConflict, "the App was uninstalled at GitHub, so the factory %s gets no token", asked.Factory)
	}
	if now.Suspended {
		return cloud.Refuse(http.StatusConflict, "the App is suspended at GitHub, so the factory %s gets no token", asked.Factory)
	}
	var ids []int64
	for _, held := range l.Repositories {
		if slices.ContainsFunc(now.Repositories, func(r cloud.GitHubRepository) bool { return r.ID == held.ID }) {
			ids = append(ids, held.ID)
		}
	}
	if len(ids) == 0 {
		return cloud.Refuse(http.StatusConflict, "the factory %s is connected to GitHub, but to no repository that the App reaches: see its page GitHub", asked.Factory)
	}
	given, err := w.GitHub.Token(r.Context(), l.Installation, ids, now.Permissions)
	if err != nil {
		w.Log.Printf("a machine got no token for git: %v", err)
		service.Fail(r.Context(), err)
		return cloud.Refuse(http.StatusBadGateway, "GitHub gave no token, and the log of the server names the status")
	}
	service.Write(out, http.StatusOK, given)
	return nil
}

func (o source) GitHub(ctx context.Context, factory string) (l cloud.GitHubLink, err error) {
	if o.github == nil {
		return l, cloud.ErrNotFound
	}
	s := sessionOf(ctx)
	if l, err = o.store.GitHub().Link(ctx, s.ID, factory, s.secret); err != nil {
		return l, err
	}
	l.Choose, l.Install = o.github.SignIn(o.base+cloud.GitHubConnectedPath, stateFor(s, atGitHub, factory)), o.github.Install()
	l.Hears = o.github.WebhookSecret != ""
	if l.Installation == 0 {
		return l, nil
	}
	now, err := o.github.Look(ctx, l.Installation)
	if err != nil {
		o.log.Printf("an installation was not read: %v", err)
		service.Fail(ctx, err)
		l.Fault = true
		return l, nil
	}
	l.Gone, l.Suspended, l.Account = now.Gone, now.Suspended, cmp.Or(now.Account, l.Account)
	if l.Gone || l.Suspended {
		return l, nil
	}
	ids := make([]int64, 0, len(now.Repositories))
	for _, r := range now.Repositories {
		ids = append(ids, r.ID)
	}
	elsewhere, err := o.store.GitHub().Elsewhere(ctx, s.ID, factory, ids)
	if err != nil {
		return l, err
	}
	kept := map[int64]cloud.GitHubRepository{}
	for _, r := range l.Repositories {
		kept[r.ID] = r
	}
	for i := range now.Repositories {
		r := &now.Repositories[i]
		r.Connected, r.Elsewhere = kept[r.ID].Connected, slices.Contains(elsewhere, r.ID)
		delete(kept, r.ID)
	}
	for _, r := range kept {
		r.Lost = true
		now.Repositories = append(now.Repositories, r)
	}
	slices.SortFunc(now.Repositories, func(a, b cloud.GitHubRepository) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	l.Repositories = now.Repositories
	return l, nil
}

func (o source) ChangeGitHub(ctx context.Context, factory string, c cloud.GitHubChange) error {
	if o.github == nil {
		return cloud.ErrNotFound
	}
	s := sessionOf(ctx)
	switch c.Do {
	case pages.DoConnect:
		return o.store.GitHub().Connect(ctx, s.ID, factory, s.secret, c.Installation)
	case pages.DoSave:
		return o.chooses(ctx, s, factory, c.Repositories)
	case pages.DoLabel:
		label := strings.TrimSpace(c.Label)
		if !shown(label) {
			return cloud.Refuse(http.StatusBadRequest, "The label is empty, too long, or holds a character that cannot be shown, and nothing was saved.")
		}
		return o.store.GitHub().Name(ctx, s.ID, factory, label)
	case pages.DoDisconnect:
		return o.store.GitHub().Disconnect(ctx, s.ID, factory)
	}
	return cloud.Refuse(http.StatusBadRequest, "This form does not say what is asked. Open the page again.")
}

func (o source) chooses(ctx context.Context, s *session, factory string, ids []int64) error {
	l, err := o.store.GitHub().Link(ctx, s.ID, factory, s.secret)
	if err != nil {
		return err
	}
	if l.Installation == 0 {
		return cloud.Refuse(http.StatusConflict, "This factory is not connected to GitHub, and nothing was saved. Open the page again.")
	}
	now, err := o.github.Look(ctx, l.Installation)
	if err != nil {
		o.log.Printf("an installation was not read: %v", err)
		service.Fail(ctx, err)
		return cloud.Refuse(http.StatusBadGateway, "GitHub does not answer now, and nothing was saved. Try it again in a minute.")
	}
	if now.Gone || now.Suspended {
		return cloud.Refuse(http.StatusConflict, "The App was uninstalled or suspended at GitHub, and nothing was saved. Open the page again.")
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	chosen := slices.DeleteFunc(now.Repositories, func(r cloud.GitHubRepository) bool {
		_, asked := slices.BinarySearch(ids, r.ID)
		return !asked
	})
	if len(chosen) != len(ids) {
		return cloud.Refuse(http.StatusConflict, "The installation does not reach one of these repositories, and nothing was saved. Open the page again.")
	}
	return o.store.GitHub().Choose(ctx, s.ID, factory, l.Installation, chosen)
}
