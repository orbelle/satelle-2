package help

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const forgeSectionHeading = "## 25. Landing through the forge's pull request"

func readDoc(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func flat(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func forgeSection(t *testing.T) string {
	t.Helper()
	spec := readDoc(t, "../docs/SPEC.md")
	_, rest, ok := strings.Cut(spec, "\n"+forgeSectionHeading+"\n")
	if !ok {
		t.Fatalf("docs/SPEC.md has no %q", forgeSectionHeading)
	}
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return flat(rest)
}

func forgeSubsection(t *testing.T, number string) string {
	t.Helper()
	sec := forgeSection(t)
	_, rest, ok := strings.Cut(sec, "### "+number+" ")
	if !ok {
		t.Fatalf("SPEC 25 has no %s", number)
	}
	if i := strings.Index(rest, "### "); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

func requirePhrases(t *testing.T, criterion, where, text string, phrases []string) {
	t.Helper()
	for _, p := range phrases {
		if !strings.Contains(text, flat(p)) {
			t.Errorf("%s: %s lacks %q", criterion, where, p)
		}
	}
}

func TestAC1ForgePRLandingModeAndOnePullRequestPerStory(t *testing.T) {
	requirePhrases(t, "AC1", "SPEC 25.1", forgeSubsection(t, "25.1"), []string{
		`landing = "forge-pr"`,
		`landing = "push" (default, today)`,
		"land_identity",
	})
	requirePhrases(t, "AC1", "SPEC 25.2", forgeSubsection(t, "25.2"), []string{
		"**Who opens it.** The driver",
		"**When.** At the story's first present",
		"opens the pull request story/<id> into main as a draft",
		"published (ready for review) when the story first enters a station that carries an approval, judge or forge gate",
		"after the update station has merged main into the branch",
		"**Title.** \"<story id>: <story title>\"",
		"`Satelle-Story: <id>`",
		"**Risk section.**",
		"**The same pull request, never a second.**",
		"it is updated, never replaced",
		"The ledger refuses a second pr.opened for an item",
	})
}

func TestAC2ForgeCheckGateReadsForgeStateThroughOneInterface(t *testing.T) {
	sec := forgeSubsection(t, "25.3")
	requirePhrases(t, "AC2", "SPEC 25.3", sec, []string{
		"The forge gate is a check gate (12.1) with builtin forge",
		"**status checks by name:**",
		"**votes:**",
		"**policy evaluation:**",
		"**mergeability;**",
		"One Go interface in a new package forge, with two implementations, forge/github (REST and GraphQL) and forge/azuredevops",
		"type Forge interface {",
		"State(ctx context.Context, pr PullRequest, revision string) (State, error)",
		"| Read | GitHub | Azure DevOps |",
		"**Unreachable is a wait, never a pass.**",
		"A gate passes only on a complete read of the state; anything less is a wait.",
		"| Condition | GitHub | Azure DevOps | Result |",
		"203 with an HTML sign-in page",
	})
	for _, cause := range []string{"cause network", "cause server", "cause rate-limit", "cause credential", "cause not-found"} {
		if !strings.Contains(sec, cause) {
			t.Errorf("AC2: SPEC 25.3's unreachable table lacks %q", cause)
		}
	}
}

func TestAC3VerdictCastAsVoteAndPersonApprovalReadFromForge(t *testing.T) {
	requirePhrases(t, "AC3", "SPEC 25.4", forgeSubsection(t, "25.4"), []string{
		"**A verdict cast as a vote.**",
		`review_identity = "review-gemini"`,
		"the driver casts the verdict on the story's pull request as that review identity",
		"the vote reports a recorded fact, never an agent's output",
		"| Verdict | GitHub | Azure DevOps |",
		"**A person's approval is read from the forge, not recorded by Satelle on their behalf.**",
		"Satelle records no approval, word, vote or principal for that person",
		"a Satelle approval or word gate (12.1) is never satisfied by a forge vote",
	})
}

func TestAC4LandingCompletesThePullRequestOnePerStory(t *testing.T) {
	requirePhrases(t, "AC4", "SPEC 25.5", forgeSubsection(t, "25.5"), []string{
		"**One pull request per story, and one story per candidate.** The design chooses one pull request per story, not one per candidate, because:",
		"landing a single story and landing a release train candidate are one act",
		"select max = 1",
		"**Complete.**",
		"merge_method merge",
		"mergeStrategy noFastForward",
		"**What is recorded as the landed revision.**",
		"records landed = M, tested = the candidate revision",
		"M is the landed revision",
	})
}

func TestAC5NeverPushProtectedBranchNeverBypassRefusalHolds(t *testing.T) {
	sec := forgeSubsection(t, "25.6")
	requirePhrases(t, "AC5", "SPEC 25.6", sec, []string{
		"**In forge-pr mode Satelle never pushes to a protected branch and never uses a bypass permission. A land the forge refuses holds the item with the forge's reason.**",
		"**A push guard.**",
		"**No bypass in any request.**",
		"bypassPolicy is false",
		"**A refusal holds.**",
		"holds the candidate and its story at the land station",
		"nothing pushes in its place",
	})
	requirePhrases(t, "AC5", "SPEC 21", flat(readDoc(t, "../docs/SPEC.md")), []string{
		"26. **Landing through the forge's pull request**",
	})
}

func TestAC6CredentialsPerForgeAndStoriesInDependencyOrder(t *testing.T) {
	creds := forgeSubsection(t, "25.7")
	requirePhrases(t, "AC6", "SPEC 25.7", creds, []string{
		"| Identity | Forge | What it is | Its access | Kept where | Which principal may use it |",
		"| Land identity | GitHub |",
		"| Land identity | Azure DevOps |",
		"| Review identity, one per reviewer | GitHub |",
		"| Review identity, one per reviewer | Azure DevOps |",
		"[forge.identities.land]",
		"None is a server secret",
	})
	requirePhrases(t, "AC6", "docs/HOSTING.md", flat(readDoc(t, "../docs/HOSTING.md")), []string{
		"#### Forge landing credentials (designed, SPEC 25; not built): not the server's",
		"| Identity | GitHub | Azure DevOps | Which principal may use it |",
		"`$XDG_CONFIG_HOME/satelle/forge/`",
	})

	stories := forgeSubsection(t, "25.11")
	order := regexp.MustCompile(`(\d+)\. docs/stories-forge/(\d\d)-[a-z-]+\.md`).FindAllStringSubmatch(stories, -1)
	if len(order) < 2 {
		t.Fatalf("AC6: SPEC 25.11 lists %d stories", len(order))
	}
	if !strings.Contains(stories, "1. docs/stories-forge/01-spike.md: a spike against a scratch repository on GitHub and one on Azure DevOps") {
		t.Error("AC6: the first story is not the spike against a scratch repository on each forge")
	}
	depends := regexp.MustCompile(`(?s)## Depends on\s+(.*?)\s+##`)
	for i, m := range order {
		if m[1] != strings.TrimLeft(m[2], "0") || m[2] != twoDigits(i+1) {
			t.Errorf("AC6: SPEC 25.11 entry %d is %s, file %s", i+1, m[1], m[2])
		}
		file := strings.TrimPrefix(regexp.MustCompile(`docs/stories-forge/\d\d-[a-z-]+\.md`).FindString(m[0]), "docs/")
		body := readDoc(t, "../docs/"+file)
		if !strings.Contains(body, "## Acceptance criteria") {
			t.Errorf("AC6: %s has no acceptance criteria", file)
		}
		dep := depends.FindStringSubmatch(body)
		if dep == nil {
			t.Errorf("AC6: %s has no Depends on", file)
			continue
		}
		for _, d := range regexp.MustCompile(`\b\d\d\b`).FindAllString(dep[1], -1) {
			if d >= m[2] {
				t.Errorf("AC6: %s depends on %s, which is not before it", file, d)
			}
		}
	}
	readme := readDoc(t, "../docs/stories-forge/README.md")
	for _, m := range order {
		name := regexp.MustCompile(`\d\d-[a-z-]+\.md`).FindString(m[0])
		if !strings.Contains(readme, "("+name+")") {
			t.Errorf("AC6: docs/stories-forge/README.md does not link %s", name)
		}
	}
}

func twoDigits(n int) string {
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
}

func TestAC7SpecContentsLinksEverySectionIncludingForgeLanding(t *testing.T) {
	spec := readDoc(t, "../docs/SPEC.md")
	_, contents, ok := strings.Cut(spec, "\n## Contents\n")
	if !ok {
		t.Fatal("AC7: docs/SPEC.md has no Contents")
	}
	if i := strings.Index(contents, "\n## "); i >= 0 {
		contents = contents[:i]
	}
	for _, line := range strings.Split(spec, "\n") {
		if !strings.HasPrefix(line, "## ") || line == "## Contents" {
			continue
		}
		title := strings.TrimPrefix(line, "## ")
		number, name, _ := strings.Cut(title, ". ")
		link := number + ". [" + name + "](#" + githubAnchor(title) + ")"
		if !strings.Contains(contents, link) {
			t.Errorf("AC7: Contents lacks %q", link)
		}
	}
	if !strings.Contains(contents, "25. [Landing through the forge's pull request](#25-landing-through-the-forges-pull-request)") {
		t.Error("AC7: Contents does not link section 25")
	}
}

func githubAnchor(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}
