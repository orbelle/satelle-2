package host

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/github"
)

const (
	AtGitHubConnected = "connected"
	AtGitHubMissing   = "missing"
	AtGitHubNotNamed  = "not named"

	connectsGitHub    = "satelle github connect"
	removesGitHub     = "satelle github remove "
	disconnectsGitHub = "satelle github disconnect"
)

type GitHubStands struct {
	Factory      string           `json:"factory"`
	Connected    bool             `json:"connected"`
	Organisation string           `json:"organisation,omitempty"`
	Uninstalled  bool             `json:"uninstalled,omitempty"`
	Suspended    bool             `json:"suspended,omitempty"`
	Repositories []GitHubStanding `json:"repositories"`
}

type GitHubStanding struct {
	Name string `json:"name"`
	Is   string `json:"is"`
	Why  string `json:"why,omitempty"`
	Run  string `json:"run,omitempty"`
	Open string `json:"open,omitempty"`
}

type namedAtGitHub struct {
	own     string
	mends   string
	names   []string
	unknown []GitHubStanding
}

var ownerAndName = regexp.MustCompile(`^/[\w.-]+/[\w.-]+$`)

func atGitHub(address string) (name string, ok bool) {
	u, err := url.Parse(strings.TrimSuffix(webOf(address, ""), "/commit/"))
	if err != nil || !slices.Contains([]string{"github.com", "ssh.github.com"}, strings.ToLower(u.Hostname())) || !ownerAndName.MatchString(u.Path) {
		return "", false
	}
	return u.Path[1:], true
}

func organisationOf(name string) string {
	owner, _, _ := strings.Cut(name, "/")
	return owner
}

func (r Repository) origin(ctx context.Context) string {
	remote, err := r.remote(ctx)
	if err != nil {
		return ""
	}
	address, _ := r.tree().line(ctx, "remote", "get-url", remote)
	return address
}

func (f *Factory) namedAtGitHub(ctx context.Context) (n namedAtGitHub, err error) {
	var c Config
	if err := f.afterSupply(ctx, func() (err error) { c, err = f.Config(ctx); return err }); err != nil {
		return n, err
	}
	n.mends = "git -C " + f.Root + " remote add origin ADDRESS"
	if remote, err := f.remote(ctx); err == nil {
		n.mends = "git -C " + f.Root + " remote set-url " + remote + " ADDRESS"
		address, err := f.tree().line(ctx, "remote", "get-url", remote)
		if err != nil {
			return n, err
		}
		if own, ok := atGitHub(address); ok {
			n.own, n.names = own, []string{own}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(c.Repositories)) {
		r := c.Repositories[key]
		address := r.URL
		if address == "" {
			if _, err := r.tree().line(ctx, "rev-parse", "--git-dir"); err != nil {
				n.unknown = append(n.unknown, GitHubStanding{Name: key, Is: AtGitHubMissing, Why: "its address is not known, for it has no url in the configuration and no checkout here", Run: "git clone ADDRESS " + r.Path})
				continue
			}
			address = r.origin(ctx)
		}
		if name, ok := atGitHub(address); ok && !holdsName(n.names, name) {
			n.names = append(n.names, name)
		}
	}
	return n, ctx.Err()
}

func holdsName(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

func standsAtGitHub(factory, page string, n namedAtGitHub, told cloud.GitHubTold) GitHubStands {
	s := GitHubStands{Factory: factory, Connected: told.Connected, Organisation: told.Organisation, Uninstalled: told.Uninstalled, Suspended: told.Suspended, Repositories: []GitHubStanding{}}
	own := organisationOf(n.own)
	organisation := own
	if told.Connected {
		organisation = told.Organisation
	}
	if n.own == "" {
		s.Repositories = append(s.Repositories, GitHubStanding{Name: factory, Is: AtGitHubMissing, Why: "the factory's own repository has no address at GitHub", Run: n.mends})
	}
	s.Repositories = append(s.Repositories, n.unknown...)
	installations := github.Site + "/organizations/" + organisation + "/settings/installations"
	for _, name := range n.names {
		is := cloud.GitHubUnreached
		for _, named := range told.Named {
			if strings.EqualFold(named.Name, name) {
				is = named.Is
			}
		}
		lost := slices.ContainsFunc(told.Repositories, func(r cloud.GitHubHeld) bool { return r.Lost && strings.EqualFold(r.Name, name) })
		r := GitHubStanding{Name: name, Is: AtGitHubMissing}
		switch {
		case told.Uninstalled:
			r.Why, r.Run = "the App was uninstalled at "+organisation+", so disconnect first, and then connect again", disconnectsGitHub
		case told.Suspended:
			r.Why, r.Open = "the App is suspended at "+organisation+", and a person ends that", installations
		case organisation == "":
			r.Why, r.Run = "which organisation is meant is not known until the factory's own repository is at GitHub", n.mends
		case !strings.EqualFold(organisationOf(name), organisation) && own != "" && !strings.EqualFold(own, organisation):
			r.Why, r.Run = "the factory is connected to "+organisation+", and its own repository is at "+own+", so disconnect first, and then connect again", disconnectsGitHub
		case !strings.EqualFold(organisationOf(name), organisation):
			r.Why, r.Open = "a factory has one installation, and that of this one is at "+organisation+"; a person can move the repository there", github.Site+"/"+name+"/settings"
		case !told.Connected:
			r.Why, r.Run, r.Open = "the factory is not connected to GitHub; the page is for a person, when no factory that you manage is connected to "+organisation+" yet", connectsGitHub, page
		case is == cloud.GitHubBelongs && !lost:
			r.Is = AtGitHubConnected
		case is == cloud.GitHubFree:
			r.Why, r.Run = "the App reaches it, and it is not in this factory yet", connectsGitHub
		case is == cloud.GitHubElsewhere:
			r.Why, r.Run = "it belongs to another factory, and the command takes it out in the folder of that one", removesGitHub+name
		default:
			r.Why, r.Open = "the App does not reach it, and a person gives it access", installations
		}
		s.Repositories = append(s.Repositories, r)
	}
	why := "the configuration does not name it"
	if len(n.unknown) != 0 {
		why += ", unless it is one of those whose address is not known"
	}
	for _, held := range told.Repositories {
		if !holdsName(n.names, held.Name) {
			s.Repositories = append(s.Repositories, GitHubStanding{Name: held.Name, Is: AtGitHubNotNamed, Why: why, Run: removesGitHub + held.Name})
		}
	}
	return s
}

func (f *Factory) asksGitHub(ctx context.Context, ask cloud.AskGitHub) (j *joined, told cloud.GitHubTold, err error) {
	if j, err = f.joined(); err != nil {
		return nil, told, err
	}
	if j == nil {
		return nil, told, errNotJoined
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return j, told, err
	}
	ask.Factory = j.Name
	told, err = s.GitHub(ctx, ask)
	return j, told, err
}

func (j *joined) pageGitHub() string { return j.Server + cloud.PageOf(j.Name) + "github" }

func (f *Factory) GitHub(ctx context.Context) (GitHubStands, error) {
	n, err := f.namedAtGitHub(ctx)
	if err != nil {
		return GitHubStands{}, err
	}
	j, told, err := f.asksGitHub(ctx, cloud.AskGitHub{Repositories: n.names})
	if err != nil {
		return GitHubStands{}, err
	}
	return standsAtGitHub(j.Name, j.pageGitHub(), n, told), nil
}

func (f *Factory) ConnectGitHub(ctx context.Context) (GitHubStands, error) {
	n, err := f.namedAtGitHub(ctx)
	if err != nil {
		return GitHubStands{}, err
	}
	j, before, err := f.asksGitHub(ctx, cloud.AskGitHub{Repositories: n.names})
	if err != nil {
		return GitHubStands{}, err
	}
	if n.own == "" && !before.Connected {
		return GitHubStands{}, errors.New("the factory's own repository has no address at GitHub, so no organisation is known to connect to, and nothing was changed; this gives it one: " + n.mends)
	}
	_, told, err := f.asksGitHub(ctx, cloud.AskGitHub{Do: cloud.GitHubConnect, Organisation: organisationOf(n.own), Repositories: n.names})
	if client.Status(err) == http.StatusConflict && !before.Connected {
		err = fmt.Errorf("%w: %s", err, j.pageGitHub())
	}
	if err != nil {
		return GitHubStands{}, err
	}
	return standsAtGitHub(j.Name, j.pageGitHub(), n, told), nil
}

func (f *Factory) RemoveGitHub(ctx context.Context, name string) (factory string, err error) {
	return f.changesGitHub(ctx, cloud.AskGitHub{Do: cloud.GitHubRemove, Repositories: []string{name}})
}

func (f *Factory) DisconnectGitHub(ctx context.Context) (factory string, err error) {
	return f.changesGitHub(ctx, cloud.AskGitHub{Do: cloud.GitHubDisconnect})
}

func (f *Factory) changesGitHub(ctx context.Context, ask cloud.AskGitHub) (factory string, err error) {
	j, _, err := f.asksGitHub(ctx, ask)
	if err != nil {
		return "", err
	}
	return j.Name, nil
}
