package migrate

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (f *fixture) ownProcess() {
	f.t.Helper()
	f.commit(f.control, map[string]string{
		".satelle/skills/factory-build/SKILL.md":   packedSkill + "Edited by the factory.\n",
		".satelle/packs.toml":                      packRecordFor("factory-build/SKILL.md", packedSkill),
		".satelle/skills/orchestrate/land.sh":      "#!/bin/sh\nexit 0\n",
		".satelle/skills/orchestrate/SKILL.md":     "orchestrate\n",
		".satelle/skills/testdata/case.json":       "{}\n",
		".satelle/workflows/release.toml":          "name = \"release\"\n",
		".satelle/repos/app/checks/integration.sh": "#!/bin/sh\nexit 0\n",
	})
}

func lostPaths(p *RepoPlan) []string {
	var out []string
	for _, l := range p.Loss {
		out = append(out, l.Member+" "+l.Kind+" "+l.Path)
	}
	slices.Sort(out)
	return out
}

func TestOwnProcessCountsEachKindPerMemberAC1(t *testing.T) {
	f := newFixture(t)
	f.ownProcess()
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"app scripts .satelle/repos/app/checks/integration.sh",
		"app workflows .satelle/repos/app/workflows/delivery.toml",
		"self queues .satelle/queues/release-app.toml",
		"self scripts .satelle/skills/orchestrate/land.sh",
		"self skills .satelle/skills/factory-build.md",
		"self skills .satelle/skills/factory-build/SKILL.md",
		"self skills .satelle/skills/orchestrate/SKILL.md",
		"self tests .satelle/skills/testdata/case.json",
		"self workflows .satelle/workflows/release.toml",
	}
	if got := lostPaths(p); !slices.Equal(got, want) {
		t.Fatalf("lost files:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(p.Refused, LossKinds) {
		t.Fatalf("refused kinds: %v", p.Refused)
	}
	if len(p.Losses) != 2 || p.Losses[0].Member != "self" || p.Losses[1].Member != "app" {
		t.Fatalf("losses: %+v", p.Losses)
	}
	if got := countsLine(p.Losses[0].Counts); got != "1 workflow, 1 queue, 2 skills, 1 script, 1 test" {
		t.Errorf("self counts: %s", got)
	}
	if got := countsLine(p.Losses[1].Counts); got != "1 workflow, 0 queues, 0 skills, 1 script, 0 tests" {
		t.Errorf("app counts: %s", got)
	}
}

func TestRepoApplyRefusesOwnProcessAndChangesNothingAC1(t *testing.T) {
	f := newFixture(t)
	f.ownProcess()
	bare := filepath.Join(f.remotes, "acme-factory.git")
	m := f.repoMigrator()
	p, err := m.Plan()
	if err != nil {
		t.Fatal(err)
	}
	before := tree(t, f.root)
	var out bytes.Buffer
	_, err = m.Apply(p, &out)
	var refusal *Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("apply was not refused: %v\n%s", err, out.String())
	}
	contains(t, "refusal", err.Error(),
		"changed nothing, pushed nothing and opened no pull request",
		"  self: 1 workflow, 1 queue, 2 skills, 1 script, 1 test",
		"  app: 1 workflow, 0 queues, 0 skills, 1 script, 0 tests",
		"list them with: satelle migrate repo --plan "+f.control,
		"accept losing them with: satelle migrate repo --accept-loss workflows,queues,skills,scripts,tests "+f.control)
	if d := diff(before, tree(t, f.root)); len(d) != 0 {
		t.Fatalf("a refused apply changed something: %v", d)
	}
	if _, err := os.Stat(f.ghLog); err == nil {
		t.Fatal("a refused apply opened a pull request")
	}
	if branches := runGit(t, f.root, "-C", bare, "branch", "--list", "satelle-2-migration-*"); branches != "" {
		t.Fatalf("a refused apply pushed %s", branches)
	}
	if out.Len() != 0 {
		t.Fatalf("a refused apply reported work: %s", out.String())
	}
}

func TestRepoPlanFirstScreenStatesLossAndRefusalAC2(t *testing.T) {
	f := newFixture(t)
	f.ownProcess()
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p.Print(&out)
	lines := strings.Split(out.String(), "\n")
	first := strings.Join(lines[:min(30, len(lines))], "\n")
	contains(t, "first screen", first,
		"Its own 1.x process has no Satelle 2 counterpart; migrating removes these, per member:",
		"  self: 1 workflow, 1 queue, 2 skills, 1 script, 1 test",
		"  app: 1 workflow, 0 queues, 0 skills, 1 script, 0 tests",
		"Applying is refused (exit 2, nothing changed)")
	refused := strings.Index(out.String(), "Applying is refused")
	for _, listing := range []string{"Satelle 2 substrate it writes:", "1.x files it removes:", lossHeading} {
		if at := strings.Index(out.String(), listing); at < refused {
			t.Errorf("%q comes before the refusal", listing)
		}
	}
	contains(t, "plan", out.String(), lossHeading+" (the factory's own 1.x process):", "  self:\n", "    .satelle/workflows/release.toml   (workflow)", "  app:\n", "    .satelle/repos/app/checks/integration.sh   (script)")
}

func TestPackShippedProcessIsNotCountedAC3(t *testing.T) {
	f := newFixture(t)
	f.packShipped()
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Loss) != 0 || len(p.Refused) != 0 || p.Refusal() != nil {
		t.Fatalf("a pack-shipped process counted as own: %v", lostPaths(p))
	}
	var out bytes.Buffer
	p.Print(&out)
	for _, absent := range []string{"Its own 1.x process", "Applying is refused", lossHeading} {
		if strings.Contains(out.String(), absent) {
			t.Errorf("the plan of a pack-shipped process says %q:\n%s", absent, out.String())
		}
	}
	if !slicesContains(p.Remove, ".satelle/workflows/default.toml") || !slicesContains(p.Remove, ".satelle/skills/factory-build/SKILL.md") {
		t.Fatalf("the pack-shipped files are not removed as before: %v", p.Remove)
	}
	p, err = Repo{Root: f.control}.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if got := lostPaths(p); !slices.Equal(got, []string{"self workflows .satelle/workflows/default.toml"}) || !p.NoV1 {
		t.Fatalf("without a 1.x binary the init-shipped workflow is not counted as own: %v", got)
	}
}

func TestAcceptLossForEveryKindOpensPullRequestsListingRemovedFilesAC4(t *testing.T) {
	f := newFixture(t)
	f.ownProcess()
	f.commit(f.app, map[string]string{".satelle/workflows/delivery.toml": "name = \"app delivery\"\n"})
	m := f.repoMigrator()
	m.Accept = []string{"workflows", "queues", "skills", "scripts"}
	p, err := m.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Refused, []string{"tests"}) {
		t.Fatalf("refused with tests not accepted: %v", p.Refused)
	}
	var refusal *Refusal
	if _, err := m.Apply(p, &bytes.Buffer{}); !errors.As(err, &refusal) || !strings.Contains(err.Error(), "not accepted: tests") {
		t.Fatalf("apply with one kind not accepted: %v", err)
	}
	m.Accept = LossKinds
	p, err = m.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var plan bytes.Buffer
	p.Print(&plan)
	contains(t, "plan", plan.String(), "--accept-loss workflows,queues,skills,scripts,tests accepts losing them")
	var out bytes.Buffer
	res, err := m.Apply(p, &out)
	if err != nil {
		t.Fatalf("apply with every kind accepted: %v\n%s", err, out.String())
	}
	if len(res.PRs) != 2 {
		t.Fatalf("pull requests: %v", res.PRs)
	}
	gh, _ := os.ReadFile(f.ghLog)
	calls := strings.Split(strings.TrimSpace(string(gh)), "--title Remove the Satelle 1.x files of app")
	if len(calls) != 2 {
		t.Fatalf("gh calls:\n%s", gh)
	}
	factoryPR, memberPR := calls[0], calls[1]
	contains(t, "factory pull request", factoryPR, lossHeading)
	for _, l := range p.Loss {
		if l.Repository == f.control && !strings.Contains(factoryPR, l.Path+"   (") {
			t.Errorf("the factory pull request does not list %s", l.Path)
		}
	}
	contains(t, "member pull request", memberPR, lossHeading+" (accepted with --accept-loss workflows,queues,skills,scripts,tests):", "  app:\n    .satelle/workflows/delivery.toml   (workflow)")
	listing := runGit(t, f.root, "-C", filepath.Join(f.remotes, "acme-factory.git"), "ls-tree", "-r", "--name-only", p.Branch)
	for _, l := range p.Loss {
		if l.Repository == f.control && slicesContains(strings.Split(listing, "\n"), l.Path) {
			t.Errorf("the accepted 1.x file %s is still on the branch", l.Path)
		}
	}
}

func TestInferredCommandsAreSuggestionsOnlyAC5(t *testing.T) {
	f := newFixture(t)
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, w := range p.Write {
		files[w.Path] = string(w.Body)
	}
	settings := files[".satelle/satelle.toml"]
	for _, inferred := range []string{"go test", "go vet", "go build", "test =", "vet =", "build ="} {
		if strings.Contains(settings, inferred) {
			t.Errorf("satelle.toml carries the inferred %q:\n%s", inferred, settings)
		}
	}
	contains(t, "satelle.toml", settings, "[members.app.commands]\npr = \"sh {scripts}/pr.sh\"\n", "validate = \"satelle validate --rev HEAD\"")
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "plan", out.String(),
		"    # build = \"go build ./...\"   (suggested from go.mod; not written to satelle.toml: the 1.x factory did not declare it)",
		"    # test = \"go test -race -count=1 ./...\"   (suggested from go.mod;",
		"    # vet = \"go vet ./...\"   (suggested from go.mod;",
		"members.app.commands.test: the 1.x factory declared no test command for it")
}

func TestHostPlanNamesAFactoryMigrateRepoWouldRefuseAC6(t *testing.T) {
	f := newFixture(t)
	f.ownProcess()
	p, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "host plan", out.String(), "factory acme-factory ("+f.control+"): not convertible by satelle migrate repo: its own 1.x process has no Satelle 2 counterpart (self: 1 workflow, 1 queue, 2 skills, 1 script, 1 test; app: 1 workflow, 0 queues, 0 skills, 1 script, 0 tests)")
	if strings.Contains(out.String(), "factory app-5678") || strings.Contains(out.String(), "factory app ("+f.app+"): not convertible") {
		t.Errorf("a member checkout is named as a factory:\n%s", out.String())
	}

	g := newFixture(t)
	g.packShipped()
	q, err := g.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	q.Print(&out)
	if strings.Contains(out.String(), "not convertible") {
		t.Fatalf("a factory of pack-shipped process is named not convertible:\n%s", out.String())
	}
}

func TestFlowScriptsAreCountedAsScriptsAC1AC2(t *testing.T) {
	f := newFixture(t)
	f.commit(f.control, map[string]string{
		".satelle/flow/land":       "#!/bin/sh\nexit 0\n",
		".satelle/flow/promote.qa": "#!/bin/sh\nexit 0\n",
		".satelle/flow/lib/common": "x=1\n",
	})
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"self scripts .satelle/flow/land", "self scripts .satelle/flow/promote.qa", "self scripts .satelle/flow/lib/common"} {
		if !slicesContains(lostPaths(p), want) {
			t.Errorf("lost files lack %q: %v", want, lostPaths(p))
		}
	}
	if !slicesContains(p.Refused, "scripts") {
		t.Fatalf("flow scripts did not refuse: %v", p.Refused)
	}
	if got := p.Losses[0].Counts["scripts"]; p.Losses[0].Member != "self" || got != 3 {
		t.Fatalf("self scripts counted %d: %+v", got, p.Losses)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "plan", out.String(), "    .satelle/flow/land   (script)")
}

func TestPackRecordedFilesOutsideSkillsAreNotCountedAC3(t *testing.T) {
	f := newFixture(t)
	workflow := "name = \"packed\"\n"
	script := "#!/bin/sh\nexit 0\n"
	records := packRecordFor("workflows/packed.toml", workflow) + "\n  [[pack.file]]\n    path = \"flow/land\"\n    sha256 = \"" + sha(script) + "\"\n"
	f.commit(f.control, map[string]string{
		".satelle/workflows/packed.toml": workflow,
		".satelle/flow/land":             script,
		".satelle/packs.toml":            records,
	}, ".satelle/skills/factory-build.md", ".satelle/queues/release-app.toml", ".satelle/repos/app/workflows/delivery.toml")
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Loss) != 0 || p.Refusal() != nil {
		t.Fatalf("pack-recorded files outside skills/ counted as own: %v", lostPaths(p))
	}
	if !slicesContains(p.Remove, ".satelle/workflows/packed.toml") || !slicesContains(p.Remove, ".satelle/flow/land") {
		t.Fatalf("the pack-recorded files are not removed as before: %v", p.Remove)
	}
}

func TestSamePathInControlAndMemberCheckoutCountsTwiceAC1AC2(t *testing.T) {
	f := newFixture(t)
	f.commit(f.app, map[string]string{".satelle/workflows/delivery.toml": "name = \"app delivery\"\n"})
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	var app *MemberLoss
	for i := range p.Losses {
		if p.Losses[i].Member == "app" {
			app = &p.Losses[i]
		}
	}
	if app == nil || app.Counts["workflows"] != 2 {
		t.Fatalf("app losses: %+v (lost %v)", p.Losses, lostPaths(p))
	}
	if err := p.Refusal(); err == nil || !strings.Contains(err.Error(), "  app: 2 workflows,") {
		t.Fatalf("refusal: %v", err)
	}
}

func TestPlanApplyCommandNamesAcceptedLossAC4(t *testing.T) {
	f := newFixture(t)
	f.ownProcess()
	m := f.repoMigrator()
	p, err := m.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if got := p.ApplyCommand(); got != "satelle migrate repo" {
		t.Errorf("refused plan apply command: %s", got)
	}
	m.Accept = LossKinds
	if p, err = m.Plan(); err != nil {
		t.Fatal(err)
	}
	if got := p.ApplyCommand(); got != "satelle migrate repo --accept-loss workflows,queues,skills,scripts,tests" {
		t.Errorf("accepted plan apply command: %s", got)
	}
	g := newFixture(t)
	g.packShipped()
	q, err := g.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	if got := q.ApplyCommand(); got != "satelle migrate repo" {
		t.Errorf("pack-shipped plan apply command: %s", got)
	}
}

func sha(body string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
}
