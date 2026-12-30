package satelle

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	ownerName = regexp.MustCompile(`(?i)\bfly` + `\.dev\b|registry` + `\.fly\.io|\bsatelle` + `\.dev\b|satelle-` + `factory|orbelle/` + `satelle-server|bobm` + `callan|\bnu` + `c\b|satelle-2-[\w-]+`)
	secretUse = regexp.MustCompile(`(?i)\bsecrets\b`)
	published = regexp.MustCompile(`(?i)^satelle-2-(images|release|(server|hub|worker)(-([0-9a-f]{40}|built)?)?)$`)
)

const oldPost = "moving-satelle-server-under-satelle-" + "factory"

var ofTheSwap = map[string]string{
	".github/workflows/swap.yml": "FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}\n",
	"scripts/release/swap.sh":    "REGISTRY=registry" + ".fly.io\n",
}

func ownerSetup(name, text string) (found []string) {
	if own := ofTheSwap[name]; own != "" {
		text = strings.ReplaceAll(text, own, "\n")
	}
	for _, named := range ownerName.FindAllString(strings.ReplaceAll(name+"\n"+text, oldPost, ""), -1) {
		if !published.MatchString(named) {
			found = append(found, named)
		}
	}
	if strings.HasPrefix(name, ".github/") {
		found = append(found, secretUse.FindAllString(text, -1)...)
	}
	return found
}

func TestNoFileNamesWhatIsTheOwnersAndNoWorkflowNeedsASecret(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files, err := toolchainCommand("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Split(strings.TrimRight(string(files), "\x00"), "\x00") {
		data, err := os.ReadFile(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.IndexByte(data, 0) >= 0 {
			data = nil
		}
		for _, named := range ownerSetup(name, string(data)) {
			t.Errorf("%s holds %q, which is of the setup of one owner", name, named)
		}
	}
}

func TestTheCheckFindsANameOfTheOwnerAndASecretAndSparesOtherText(t *testing.T) {
	t.Parallel()
	const (
		workflow = ".github/workflows/x.yml"
		swap     = ".github/workflows/swap.yml"
		script   = "scripts/release/swap.sh"
		token    = "FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}\n"
	)
	for _, c := range []struct{ name, text string }{
		{"x.sh", "https://$APP.fl" + "y.dev/healthz"},
		{"x.sh", "registry." + "fly.io/app"},
		{"x.md", "https://v2.satelle" + ".dev/f/"},
		{"x.md", "satelle-" + "factory lists it"},
		{"x.css", "orbelle/" + "satelle-server"},
		{"x_test.go", "omarchy-bobm" + "callan-home"},
		{"x.md", "--machine nu" + "c"},
		{"x.md", "satelle-2-" + "infra owns it"},
		{"x.md", "satelle-2-server-" + "prod"},
		{"x.md", "satelle-2-hub-" + "staging.example"},
		{"x.md", "SATELLE-" + "FACTORY on Fl" + "y.dev"},
		{"satelle-2-" + "remotes.md", ""},
		{workflow, "TOKEN: ${{ secrets.TOKEN }}"},
		{workflow, "TOKEN: ${{ secrets['TOKEN'] }}"},
		{workflow, "    secrets: inherit"},
		{workflow, "TOKEN: ${{ SECRETS.TOKEN }}"},
		{workflow, token},
		{swap, "TOKEN: ${{ secrets.TOKEN }}\n"},
		{swap, "FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN_OF_ALL }}\n"},
		{swap, "    secrets: inherit\n"},
		{swap, "ADDRESS: https://app.fl" + "y.dev\n"},
		{script, "ADDRESS=https://$FLY_APP.fl" + "y.dev\n"},
		{script, "REGISTRY=registry" + ".fly.io/app\n"},
		{"scripts/release/push.sh", "REGISTRY=registry" + ".fly.io\n"},
		{workflow, "if: contains(github.ref, ' #') && secrets.TOKEN != ''"},
	} {
		if len(ownerSetup(c.name, c.text)) == 0 {
			t.Errorf("the check passes %q in %s", c.text, c.name)
		}
	}
	for _, c := range []struct{ name, text string }{
		{"x.md", "satelle-2-server:COMMIT, satelle-2-hub and ghcr.io/orbelle/satelle-2-worker"},
		{"x.md", "satelle-2-server-" + strings.Repeat("0a", 20) + ".oci.tar and satelle-2-worker-$COMMIT.oci.tar"},
		{"x.md", "https://github.com/orbelle/satelle-2/releases"},
		{"x.md", "https://satelle.example and the secrets of the server"},
		{"cloud/blog/posts/" + oldPost + ".md", "/blog/" + oldPost},
		{workflow, "GH_TOKEN: ${{ github.token }}"},
		{swap, token},
		{script, "REGISTRY=registry" + ".fly.io\n"},
	} {
		if found := ownerSetup(c.name, c.text); len(found) != 0 {
			t.Errorf("the check finds %q in %q", found, c.text)
		}
	}
}
