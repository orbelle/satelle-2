package pages

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	DoConnect = "connect"
	DoSave    = "save"
	DoLabel   = "label"

	atGitHub = "github"
)

type githubPage struct {
	cloud.GitHubLink
	At      string
	Members string
	None    bool
	Waits   bool
}

func (c githubPage) here() string { return c.Members }

func (c githubPage) Stands() bool { return !c.Gone && !c.Suspended && !c.Fault }

func (c githubPage) Confirmed() bool {
	return slices.ContainsFunc(c.GitHubLink.Repositories, func(r cloud.GitHubRepository) bool { return r.Connected })
}

func (c githubPage) Lost() (all []cloud.GitHubRepository) {
	for _, r := range c.GitHubLink.Repositories {
		if r.Lost {
			all = append(all, r)
		}
	}
	return all
}

type offeredRepository struct {
	cloud.GitHubRepository
	Named  bool
	Ticked bool
}

func (k *kept) known() []string { return slices.Concat(k.homes(), k.rules().Repositories) }

func (p page) Repositories() (all []offeredRepository) {
	c, known := p.Content.(githubPage), p.kept.known()
	confirmed := c.Confirmed()
	for _, r := range c.GitHubLink.Repositories {
		if r.Lost {
			continue
		}
		o := offeredRepository{GitHubRepository: r, Named: r.NamedIn(known), Ticked: r.Connected}
		if !confirmed {
			o.Ticked = o.Named && !r.Elsewhere
		}
		all = append(all, o)
	}
	return all
}

func GitHubAt(factory string) string { return Address(factory) + atGitHub }

func (c people) GitHubPage() string {
	if !c.GitHub {
		return ""
	}
	return strings.TrimSuffix(c.At, atMembers) + atGitHub
}

func (h *Pages) github(w http.ResponseWriter, r *http.Request) error {
	factory := r.PathValue("factory")
	link, err := h.source.GitHub(r.Context(), factory)
	if err != nil {
		return err
	}
	asked := r.URL.Query()
	h.shows(w, r, "github", "GitHub", githubPage{GitHubLink: link, At: GitHubAt(factory), Members: Address(factory) + atMembers,
		None: asked.Has("none") && len(link.Offers) == 0, Waits: asked.Has("waits")})
	return nil
}

func (h *Pages) NamesAtGitHub(ctx context.Context, factory string) ([]string, error) {
	f, err := h.find(ctx, factory, engine.RightManage)
	if err != nil {
		return nil, err
	}
	set, err := h.source.Repositories(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	k := newKept(f.ID, f.Name)
	k.applied.Sets = map[string]*engine.Set{k.applied.Current: set}
	return k.known(), nil
}

func (h *Pages) changeGitHub(w http.ResponseWriter, r *http.Request) error {
	factory := r.PathValue("factory")
	change := cloud.GitHubChange{Do: r.PostFormValue("do"), Label: r.PostFormValue("label")}
	change.Installation, _ = strconv.ParseInt(r.PostFormValue("installation"), 10, 64)
	for _, value := range r.PostForm["repository"] {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return cloud.Refuse(http.StatusBadRequest, "This form does not say which repository is meant. Open the page again.")
		}
		change.Repositories = append(change.Repositories, id)
	}
	if change.Do == DoConnect {
		names, err := h.NamesAtGitHub(r.Context(), factory)
		if err != nil {
			return err
		}
		change.Names = names
	}
	if err := h.source.ChangeGitHub(r.Context(), factory, change); err != nil {
		return err
	}
	http.Redirect(w, r, GitHubAt(factory), http.StatusSeeOther)
	return nil
}
