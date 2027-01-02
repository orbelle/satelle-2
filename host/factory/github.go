package factory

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
)

const AtGitHubConnected = "connected"

const AtGitHubMissing = "missing"

const AtGitHubNotNamed = "not named"

const siteOfGitHub = "https://github.com"

const connectsGitHub = "satelle github connect"

const removesGitHub = "satelle github remove "

const disconnectsGitHub = "satelle github disconnect"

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

type NamedAtGitHub struct {
	Own     string
	Mends   string
	Names   []string
	Unknown []GitHubStanding
}

var ownerAndName = regexp.MustCompile(`^/[\w.-]+/[\w.-]+$`)

func AtGitHub(address string) (name string, ok bool) {
	u, err := url.Parse(strings.TrimSuffix(WebOf(address, ""), "/commit/"))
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
	remote, err := r.Remote(ctx)
	if err != nil {
		return ""
	}
	address, _ := r.Tree().Line(ctx, "remote", "get-url", remote)
	return address
}

func (f *Factory) namedAtGitHub(ctx context.Context) (n NamedAtGitHub, err error) {
	var c Config
	if err := f.AfterSupply(ctx, func() (err error) { c, err = f.Config(ctx); return err }); err != nil {
		return n, err
	}
	n.Mends = "git -C " + f.Root + " remote add origin ADDRESS"
	if remote, err := f.Remote(ctx); err == nil {
		n.Mends = "git -C " + f.Root + " remote set-url " + remote + " ADDRESS"
		address, err := f.Tree().Line(ctx, "remote", "get-url", remote)
		if err != nil {
			return n, err
		}
		if own, ok := AtGitHub(address); ok {
			n.Own, n.Names = own, []string{own}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(c.Repositories)) {
		r := c.Repositories[key]
		address := r.URL
		if address == "" {
			if _, err := r.Tree().Line(ctx, "rev-parse", "--git-dir"); err != nil {
				n.Unknown = append(n.Unknown, GitHubStanding{Name: key, Is: AtGitHubMissing, Why: "its address is not known, for it has no url in the configuration and no checkout here", Run: "git clone ADDRESS " + r.Path})
				continue
			}
			address = r.origin(ctx)
		}
		if name, ok := AtGitHub(address); ok && !holdsName(n.Names, name) {
			n.Names = append(n.Names, name)
		}
	}
	return n, ctx.Err()
}

func holdsName(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

func StandsAtGitHub(factory, page string, n NamedAtGitHub, told cloud.GitHubTold) GitHubStands {
	s := GitHubStands{Factory: factory, Connected: told.Connected, Organisation: told.Organisation, Uninstalled: told.Uninstalled, Suspended: told.Suspended, Repositories: []GitHubStanding{}}
	own := organisationOf(n.Own)
	organisation := own
	if told.Connected {
		organisation = told.Organisation
	}
	if n.Own == "" {
		s.Repositories = append(s.Repositories, GitHubStanding{Name: factory, Is: AtGitHubMissing, Why: "the factory's own repository has no address at GitHub", Run: n.Mends})
	}
	s.Repositories = append(s.Repositories, n.Unknown...)
	installations := siteOfGitHub + "/organizations/" + organisation + "/settings/installations"
	for _, name := range n.Names {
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
			r.Why, r.Run = "which organisation is meant is not known until the factory's own repository is at GitHub", n.Mends
		case !strings.EqualFold(organisationOf(name), organisation) && own != "" && !strings.EqualFold(own, organisation):
			r.Why, r.Run = "the factory is connected to "+organisation+", and its own repository is at "+own+", so disconnect first, and then connect again", disconnectsGitHub
		case !strings.EqualFold(organisationOf(name), organisation):
			r.Why, r.Open = "a factory has one installation, and that of this one is at "+organisation+"; a person can move the repository there", siteOfGitHub+"/"+name+"/settings"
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
	if len(n.Unknown) != 0 {
		why += ", unless it is one of those whose address is not known"
	}
	for _, held := range told.Repositories {
		if !holdsName(n.Names, held.Name) {
			s.Repositories = append(s.Repositories, GitHubStanding{Name: held.Name, Is: AtGitHubNotNamed, Why: why, Run: removesGitHub + held.Name})
		}
	}
	return s
}

func (f *Factory) asksGitHub(ctx context.Context, ask cloud.AskGitHub) (j *Membership, told cloud.GitHubTold, err error) {
	if j, err = f.Membership(); err != nil {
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

func (j *Membership) pageGitHub() string { return j.Server + cloud.PageOf(j.Name) + "github" }

func (f *Factory) GitHub(ctx context.Context) (GitHubStands, error) {
	n, err := f.namedAtGitHub(ctx)
	if err != nil {
		return GitHubStands{}, err
	}
	j, told, err := f.asksGitHub(ctx, cloud.AskGitHub{Repositories: n.Names})
	if err != nil {
		return GitHubStands{}, err
	}
	return StandsAtGitHub(j.Name, j.pageGitHub(), n, told), nil
}

func (f *Factory) ConnectGitHub(ctx context.Context) (GitHubStands, error) {
	n, err := f.namedAtGitHub(ctx)
	if err != nil {
		return GitHubStands{}, err
	}
	j, before, err := f.asksGitHub(ctx, cloud.AskGitHub{Repositories: n.Names})
	if err != nil {
		return GitHubStands{}, err
	}
	if n.Own == "" && !before.Connected {
		return GitHubStands{}, errors.New("the factory's own repository has no address at GitHub, so no organisation is known to connect to, and nothing was changed; this gives it one: " + n.Mends)
	}
	_, told, err := f.asksGitHub(ctx, cloud.AskGitHub{Do: cloud.GitHubConnect, Organisation: organisationOf(n.Own), Repositories: n.Names})
	if client.Status(err) == http.StatusConflict && !before.Connected {
		err = fmt.Errorf("%w: %s", err, j.pageGitHub())
	}
	if err != nil {
		return GitHubStands{}, err
	}
	return StandsAtGitHub(j.Name, j.pageGitHub(), n, told), nil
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
