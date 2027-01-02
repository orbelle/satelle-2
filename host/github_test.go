package host

import (
	"reflect"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
)

func TestARepositoryAtGitHubIsKnownByEachFormOfItsAddress(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"https://github.com/acme/barn.git":              "acme/barn",
		"https://github.com/acme/barn":                  "acme/barn",
		"https://GitHub.com/Acme/the.barn_2/":           "Acme/the.barn_2",
		"https://ann:a-secret@github.com/acme/barn.git": "acme/barn",
		"git@github.com:acme/barn.git":                  "acme/barn",
		"ssh://git@github.com/acme/barn.git":            "acme/barn",
		"ssh://git@ssh.github.com:443/acme/barn.git":    "acme/barn",
		"":                                      "",
		"/srv/github.com/acme/barn.git":         "",
		"https://git.example.com/acme/barn.git": "",
		"https://github.com.example.com/acme/barn.git": "",
		"git@git.example.com:acme/barn.git":            "",
		"https://github.com/acme":                      "",
		"https://github.com/acme/barn/tree/main":       "",
		"https://github.com/acme/$(touch%20something)": "",
		"https://git.example.com/github.com/acme/barn": "",
		"https://github.com@git.example.com/acme/barn": "",
	} {
		if got, ok := atGitHub(address); got != want || ok != (want != "") {
			t.Errorf("%q is %q, %t at GitHub, and not %q", address, got, ok, want)
		}
	}
}

func TestEachRepositoryThatIsMissingAtGitHubHasItsNextStep(t *testing.T) {
	t.Parallel()
	const (
		page          = "https://satelle.example/f/press/github"
		installations = "https://github.com/organizations/acme/settings/installations"
		gives         = "git -C /press remote add origin ADDRESS"
		clones        = "git clone ADDRESS /barn"
	)
	type next struct{ name, is, run, open string }
	is := func(name, is string) []cloud.GitHubNamed { return []cloud.GitHubNamed{{Name: name, Is: is}} }
	holds := func(all ...cloud.GitHubHeld) []cloud.GitHubHeld { return all }
	own := namedAtGitHub{own: "acme/press", names: []string{"acme/press"}}
	barn := cloud.GitHubHeld{Name: "acme/barn"}
	for what, c := range map[string]struct {
		named namedAtGitHub
		told  cloud.GitHubTold
		want  []next
	}{
		"it is connected, in other letters": {own, cloud.GitHubTold{Connected: true, Organisation: "Acme", Repositories: holds(cloud.GitHubHeld{Name: "Acme/Press"}), Named: is("acme/press", cloud.GitHubBelongs)},
			[]next{{"acme/press", AtGitHubConnected, "", ""}}},
		"nothing is connected": {own, cloud.GitHubTold{Named: is("acme/press", cloud.GitHubUnreached)},
			[]next{{"acme/press", AtGitHubMissing, "satelle github connect", page}}},
		"it is free": {own, cloud.GitHubTold{Connected: true, Organisation: "acme", Named: is("acme/press", cloud.GitHubFree)},
			[]next{{"acme/press", AtGitHubMissing, "satelle github connect", ""}}},
		"the App does not reach it": {own, cloud.GitHubTold{Connected: true, Organisation: "acme", Named: is("acme/press", cloud.GitHubUnreached)},
			[]next{{"acme/press", AtGitHubMissing, "", installations}}},
		"the App lost it": {own, cloud.GitHubTold{Connected: true, Organisation: "acme", Repositories: holds(cloud.GitHubHeld{Name: "acme/press", Lost: true}), Named: is("acme/press", cloud.GitHubBelongs)},
			[]next{{"acme/press", AtGitHubMissing, "", installations}}},
		"it belongs to another factory": {own, cloud.GitHubTold{Connected: true, Organisation: "acme", Named: is("acme/press", cloud.GitHubElsewhere)},
			[]next{{"acme/press", AtGitHubMissing, "satelle github remove acme/press", ""}}},
		"the App is uninstalled": {own, cloud.GitHubTold{Connected: true, Organisation: "acme", Uninstalled: true, Named: is("acme/press", cloud.GitHubBelongs)},
			[]next{{"acme/press", AtGitHubMissing, "satelle github disconnect", ""}}},
		"the App is suspended": {own, cloud.GitHubTold{Connected: true, Organisation: "acme", Suspended: true, Named: is("acme/press", cloud.GitHubBelongs)},
			[]next{{"acme/press", AtGitHubMissing, "", installations}}},
		"the connection is that of another organisation": {own, cloud.GitHubTold{Connected: true, Organisation: "mill", Named: is("acme/press", cloud.GitHubUnreached)},
			[]next{{"acme/press", AtGitHubMissing, "satelle github disconnect", ""}}},
		"another repository is in another organisation": {namedAtGitHub{own: "acme/press", names: []string{"acme/press", "strangers/vault"}}, cloud.GitHubTold{},
			[]next{{"acme/press", AtGitHubMissing, "satelle github connect", page}, {"strangers/vault", AtGitHubMissing, "", "https://github.com/strangers/vault/settings"}}},
		"its own repository is not at GitHub": {namedAtGitHub{mends: gives, names: []string{"acme/barn"}}, cloud.GitHubTold{},
			[]next{{"press", AtGitHubMissing, gives, ""}, {"acme/barn", AtGitHubMissing, gives, ""}}},
		"one is held that the configuration does not name": {own, cloud.GitHubTold{Connected: true, Organisation: "acme", Repositories: holds(barn, cloud.GitHubHeld{Name: "acme/press"}), Named: is("acme/press", cloud.GitHubBelongs)},
			[]next{{"acme/press", AtGitHubConnected, "", ""}, {"acme/barn", AtGitHubNotNamed, "satelle github remove acme/barn", ""}}},
		"the address of one is not known": {namedAtGitHub{own: "acme/press", names: []string{"acme/press"}, unknown: []GitHubStanding{{Name: "barn", Is: AtGitHubMissing, Why: "no address", Run: clones}}},
			cloud.GitHubTold{Connected: true, Organisation: "acme", Repositories: holds(cloud.GitHubHeld{Name: "acme/press"}), Named: is("acme/press", cloud.GitHubBelongs)},
			[]next{{"barn", AtGitHubMissing, clones, ""}, {"acme/press", AtGitHubConnected, "", ""}}},
	} {
		var got []next
		for _, r := range standsAtGitHub("press", page, c.named, c.told).Repositories {
			got = append(got, next{r.Name, r.Is, r.Run, r.Open})
			if (r.Why == "") != (r.Is == AtGitHubConnected) {
				t.Errorf("%s: %s is %s for the reason %q", what, r.Name, r.Is, r.Why)
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: it says\n%q\nand not\n%q", what, got, c.want)
		}
	}
}
