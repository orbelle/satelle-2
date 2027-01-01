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
	"strconv"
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
		return cloud.Refuse(http.StatusBadRequest, "This was not started in this browser. Open the page GitHub of the factory, and connect it there.")
	}
	if !s.In(factory).May(staff.Manage) {
		return errNoPage
	}
	to := pages.GitHubAt(factory)
	if q.Get("setup_action") == "request" {
		http.Redirect(out, r, to+"?waits=1", http.StatusSeeOther)
		return nil
	}
	if q.Get("code") == "" {
		return cloud.Refuse(http.StatusBadRequest, "GitHub did not say who you are there, and nothing was changed.")
	}
	reached, err := w.GitHub.Reached(r.Context(), q.Get("code"), w.Base+cloud.GitHubConnectedPath)
	if err != nil {
		w.Log.Printf("no installation was offered: %v", err)
		service.Fail(r.Context(), err)
		return cloud.Refuse(http.StatusBadGateway, "GitHub did not say which installations you reach. Connect the factory again.")
	}
	picked := reached
	if q.Has("installation_id") {
		picked = slices.DeleteFunc(slices.Clone(reached), func(i cloud.GitHubInstallation) bool {
			return strconv.FormatInt(i.ID, 10) != q.Get("installation_id")
		})
	}
	if len(picked) == 1 {
		names, err := w.pages.NamesAtGitHub(context.WithValue(r.Context(), sessionKey{}, &s), factory)
		if err != nil {
			return err
		}
		err = w.connects(r.Context(), &s, factory, picked, cloud.GitHubChange{Installation: picked[0].ID, Names: names})
		if err != nil {
			return err
		}
	} else if err := w.store.GitHub().Offer(r.Context(), s.ID, factory, s.secret, reached); err != nil {
		return err
	}
	if len(reached) == 0 {
		to += "?none=1"
	}
	http.Redirect(out, r, to, http.StatusSeeOther)
	return nil
}

func (w *web) connects(ctx context.Context, s *session, factory string, reached []cloud.GitHubInstallation, c cloud.GitHubChange) error {
	var named []cloud.GitHubRepository
	now, err := w.GitHub.Look(ctx, c.Installation)
	if err != nil {
		w.Log.Printf("an installation was not read: %v", err)
		service.Fail(ctx, err)
	} else if !now.Gone && !now.Suspended {
		named = slices.DeleteFunc(now.Repositories, func(r cloud.GitHubRepository) bool { return !r.NamedIn(c.Names) })
	}
	return w.store.GitHub().Connect(ctx, s.ID, factory, s.secret, reached, c.Installation, named)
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

func (w *web) gitHub(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.AskGitHub
	who, err := w.ofMachine(out, r, &asked)
	if err != nil {
		return err
	}
	told, err := w.changesGitHub(r.Context(), who, asked)
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusNotFound, "no such factory has joined")
	}
	if err != nil {
		return err
	}
	service.Write(out, http.StatusOK, told)
	return nil
}

func (w *web) changesGitHub(ctx context.Context, who store.Holder, asked cloud.AskGitHub) (told cloud.GitHubTold, err error) {
	switch asked.Do {
	case "", cloud.GitHubConnect, cloud.GitHubDisconnect:
	case cloud.GitHubRemove:
		if len(asked.Repositories) != 1 {
			return told, cloud.Refuse(http.StatusBadRequest, "%s takes out one repository, and %d are named", asked.Do, len(asked.Repositories))
		}
	default:
		return told, cloud.Refuse(http.StatusBadRequest, "do is none of %s, %s and %s", cloud.GitHubConnect, cloud.GitHubRemove, cloud.GitHubDisconnect)
	}
	held := w.store.GitHub()
	l, err := held.Held(ctx, who, asked.Factory, asked.Do != "")
	if err != nil {
		return told, err
	}
	if w.GitHub == nil {
		return told, cloud.Refuse(http.StatusConflict, "the factory %s is not connected to GitHub, for this server has no GitHub App", asked.Factory)
	}
	if asked.Do == cloud.GitHubDisconnect {
		return tells(cloud.GitHubLink{}, asked.Repositories), held.Disconnect(ctx, who.ID, asked.Factory)
	}
	var now github.Standing
	connected := l.Installation != 0
	switch {
	case connected:
		now, err = w.looks(ctx, l.Installation)
	case asked.Do == cloud.GitHubConnect:
		l.Installation, now, err = w.reaches(ctx, who, asked.Organisation)
	case asked.Do == cloud.GitHubRemove:
		return told, cloud.Refuse(http.StatusConflict, "the factory %s is not connected to GitHub, and nothing was changed", asked.Factory)
	default:
		return tells(l, asked.Repositories), nil
	}
	if err != nil {
		return told, err
	}
	if err := compared(ctx, held, who.ID, asked.Factory, &l, now); err != nil {
		return told, err
	}
	switch asked.Do {
	case "":
		return tells(l, asked.Repositories), nil
	case cloud.GitHubConnect:
		if connected && asked.Organisation != "" && !strings.EqualFold(asked.Organisation, l.Account) {
			return told, cloud.Refuse(http.StatusConflict, "the factory %s is connected to %s already, and nothing was changed. Disconnect it first", asked.Factory, l.Account)
		}
		chosen := slices.DeleteFunc(slices.Clone(l.Repositories), func(r cloud.GitHubRepository) bool {
			return r.Connected || r.Elsewhere || !slices.ContainsFunc(asked.Repositories, func(name string) bool { return strings.EqualFold(name, r.Name) })
		})
		if connected && len(chosen) == 0 {
			return tells(l, asked.Repositories), nil
		}
		err = held.Add(ctx, who, asked.Factory, cloud.GitHubInstallation{ID: l.Installation, Account: l.Account}, chosen)
	case cloud.GitHubRemove:
		i := slices.IndexFunc(l.Repositories, func(r cloud.GitHubRepository) bool {
			return r.Connected && strings.EqualFold(r.Name, asked.Repositories[0])
		})
		if i < 0 {
			return told, cloud.Refuse(http.StatusConflict, "%s does not belong to this factory, and nothing was changed", asked.Repositories[0])
		}
		err = held.Remove(ctx, who.ID, asked.Factory, l.Repositories[i].ID)
	}
	if err != nil {
		return told, err
	}
	if l, err = held.Held(ctx, who, asked.Factory, false); err != nil {
		return told, err
	}
	if l.Installation != 0 {
		err = compared(ctx, held, who.ID, asked.Factory, &l, now)
	}
	return tells(l, asked.Repositories), err
}

func (w *web) looks(ctx context.Context, installation int64) (github.Standing, error) {
	now, err := w.GitHub.Look(ctx, installation)
	if err != nil {
		w.Log.Printf("an installation was not read: %v", err)
		service.Fail(ctx, err)
		return now, cloud.Refuse(http.StatusBadGateway, "GitHub does not answer now, and nothing was changed")
	}
	return now, nil
}

func (w *web) reaches(ctx context.Context, who store.Holder, organisation string) (installation int64, now github.Standing, err error) {
	if organisation == "" {
		return 0, now, cloud.Refuse(http.StatusBadRequest, "the factory is not connected to GitHub, so the request has to name the organisation")
	}
	all, err := w.store.GitHub().Installations(ctx, who)
	if err != nil {
		return 0, now, err
	}
	named := func(i cloud.GitHubInstallation) int {
		if strings.EqualFold(i.Account, organisation) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(all, func(a, b cloud.GitHubInstallation) int { return cmp.Compare(named(a), named(b)) })
	var failed error
	for _, i := range all {
		now, err := w.looks(ctx, i.ID)
		if err != nil {
			failed = err
			continue
		}
		if !now.Gone && strings.EqualFold(now.Account, organisation) {
			return i.ID, now, nil
		}
	}
	if failed != nil {
		return 0, now, failed
	}
	return 0, now, cloud.Refuse(http.StatusConflict, "no factory that %s manages, and that this sign-in reaches, is connected to an installation of %s, and nothing was changed. A person connects one at GitHub first, on the page GitHub of a factory", who.Principal, organisation)
}

func tells(l cloud.GitHubLink, names []string) cloud.GitHubTold {
	told := cloud.GitHubTold{Connected: l.Installation != 0, Organisation: l.Account, Uninstalled: l.Gone, Suspended: l.Suspended, Repositories: []cloud.GitHubHeld{}}
	for _, r := range l.Repositories {
		if r.Connected {
			told.Repositories = append(told.Repositories, cloud.GitHubHeld{Name: r.Name, Lost: r.Lost})
		}
	}
	for _, name := range names {
		is := cloud.GitHubUnreached
		for _, r := range l.Repositories {
			if !strings.EqualFold(r.Name, name) {
				continue
			}
			switch {
			case r.Connected:
				is = cloud.GitHubBelongs
			case r.Elsewhere:
				is = cloud.GitHubElsewhere
			default:
				is = cloud.GitHubFree
			}
			if !r.Lost {
				break
			}
		}
		told.Named = append(told.Named, cloud.GitHubNamed{Name: name, Is: is})
	}
	return told
}

func (o source) GitHub(ctx context.Context, factory string) (l cloud.GitHubLink, err error) {
	if o.github == nil {
		return l, cloud.ErrNotFound
	}
	s := sessionOf(ctx)
	if l, err = o.store.GitHub().Link(ctx, s.ID, factory, s.secret); err != nil {
		return l, err
	}
	state := stateFor(s, atGitHub, factory)
	l.Choose, l.Install = o.github.SignIn(o.base+cloud.GitHubConnectedPath, state), o.github.Install(state)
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
	err = compared(ctx, o.store.GitHub(), s.ID, factory, &l, now)
	return l, err
}

func compared(ctx context.Context, held store.GitHub, account int64, factory string, l *cloud.GitHubLink, now github.Standing) error {
	l.Gone, l.Suspended, l.Account = now.Gone, now.Suspended, cmp.Or(now.Account, l.Account)
	if l.Gone || l.Suspended {
		return nil
	}
	all := slices.Clone(now.Repositories)
	ids := make([]int64, 0, len(all))
	for _, r := range all {
		ids = append(ids, r.ID)
	}
	elsewhere, err := held.Elsewhere(ctx, account, factory, ids)
	if err != nil {
		return err
	}
	kept := map[int64]cloud.GitHubRepository{}
	for _, r := range l.Repositories {
		kept[r.ID] = r
	}
	for i := range all {
		r := &all[i]
		r.Connected, r.Elsewhere = kept[r.ID].Connected, slices.Contains(elsewhere, r.ID)
		delete(kept, r.ID)
	}
	for _, r := range kept {
		r.Lost = true
		all = append(all, r)
	}
	slices.SortFunc(all, func(a, b cloud.GitHubRepository) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	l.Repositories = all
	return nil
}

func (o source) ChangeGitHub(ctx context.Context, factory string, c cloud.GitHubChange) error {
	if o.github == nil {
		return cloud.ErrNotFound
	}
	s := sessionOf(ctx)
	switch c.Do {
	case pages.DoConnect:
		return o.web.connects(ctx, s, factory, nil, c)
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
