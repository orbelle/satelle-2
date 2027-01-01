package pages

import (
	"context"
	"errors"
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

func (k *kept) names(repository string) bool {
	_, name, _ := strings.Cut(repository, "/")
	return slices.ContainsFunc(slices.Concat(k.homes(), k.rules().Repositories), func(known string) bool { return strings.EqualFold(known, name) })
}

func (p page) Repositories() []offeredRepository { return p.kept.offered(p.Content.(githubPage)) }

func (k *kept) offered(c githubPage) (all []offeredRepository) {
	confirmed := c.Confirmed()
	for _, r := range c.GitHubLink.Repositories {
		if r.Lost {
			continue
		}
		o := offeredRepository{GitHubRepository: r, Named: k.names(r.Name), Ticked: r.Connected}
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

func (h *Pages) ConnectGitHub(ctx context.Context, factory string, installation int64) error {
	if err := h.source.ChangeGitHub(ctx, factory, cloud.GitHubChange{Do: DoConnect, Installation: installation}); err != nil {
		return err
	}
	link, err := h.source.GitHub(ctx, factory)
	if err != nil {
		return err
	}
	c := githubPage{GitHubLink: link}
	if !c.Stands() {
		return nil
	}
	var chosen []cloud.GitHubRepository
	_, err = h.read(ctx, factory, engine.RightManage, func(_ Factory, k *kept) (Answer, error) {
		for _, r := range k.offered(c) {
			if r.Ticked {
				chosen = append(chosen, r.GitHubRepository)
			}
		}
		return Answer{}, nil
	})
	if errors.Is(err, errReading) {
		return nil
	}
	if err != nil || len(chosen) == 0 {
		return err
	}
	return h.source.AddGitHub(ctx, factory, cloud.GitHubInstallation{ID: installation, Account: link.Account}, chosen)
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
	var err error
	if change.Do == DoConnect {
		err = h.ConnectGitHub(r.Context(), factory, change.Installation)
	} else {
		err = h.source.ChangeGitHub(r.Context(), factory, change)
	}
	if err != nil {
		return err
	}
	http.Redirect(w, r, GitHubAt(factory), http.StatusSeeOther)
	return nil
}
