package kernel

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestKaizenAndFlowKeysAreValidated(t *testing.T) {
	zero, two := 0, 2
	cases := map[string]struct {
		p    Process
		want string
	}{
		"bad window":       {Process{Repository: Repository{Flow: &FlowSettings{Window: "fortnight"}}}, "flow.window"},
		"bad stale age":    {Process{Repository: Repository{Flow: &FlowSettings{StaleAge: "0d"}}}, "flow.stale_age"},
		"bad stale after":  {Process{Repository: Repository{Flow: &FlowSettings{StaleAfter: "soon"}}}, "flow.stale_after"},
		"zero stale after": {Process{Repository: Repository{Flow: &FlowSettings{StaleAfter: "0d"}}}, "flow.stale_after"},
		"zero repeat":      {Process{Repository: Repository{Kaizen: &KaizenSettings{Skill: "k", Roster: "r", Repeat: &zero, Workflow: "w"}}}, "kaizen.repeat"},
		"no skill":         {Process{Repository: Repository{Kaizen: &KaizenSettings{Roster: "r"}}}, "kaizen.skill"},
		"no roster":        {Process{Repository: Repository{Kaizen: &KaizenSettings{Skill: "k", Repeat: &two, Workflow: "w"}}}, "kaizen.roster"},
		"no repeat":        {Process{Repository: Repository{Kaizen: &KaizenSettings{Skill: "k", Roster: "r", Workflow: "w"}}}, "kaizen.repeat"},
		"no workflow":      {Process{Repository: Repository{Kaizen: &KaizenSettings{Skill: "k", Roster: "r", Repeat: &two}}}, "kaizen.workflow"},
		"unknown member":   {Process{Repository: Repository{Kaizen: &KaizenSettings{Skill: "k", Roster: "r", Repeat: &two, Workflow: "w", Member: "m"}}}, "kaizen.member"},
	}
	for name, c := range cases {
		c.p.AgentDeclarations.Rosters = map[string][]string{"r": {}}
		c.p.Workflows = map[string]Flow{"w": {Kind: "story"}}
		ds := append(c.p.diagnoseFlow(), c.p.diagnoseKaizen()...)
		found := false
		for _, d := range ds {
			found = found || d.Location == c.want
		}
		if !found {
			t.Errorf("%s: no diagnostic at %s in %v", name, c.want, ds)
		}
	}
	ok := Process{Repository: Repository{Flow: &FlowSettings{Window: "14d", StaleAge: "7d", StaleAfter: "30d"},
		Kaizen: &KaizenSettings{Skill: "k", Roster: "r", Repeat: &two, Workflow: "w"}}}
	ok.AgentDeclarations.Rosters = map[string][]string{"r": {}}
	ok.Workflows = map[string]Flow{"w": {Kind: "story"}}
	if ds := append(ok.diagnoseFlow(), ok.diagnoseKaizen()...); len(ds) != 0 {
		t.Fatalf("a complete declaration: %v", ds)
	}
}

func TestAC8TheKernelHoldsNoDefaultForTheReviewOrFlowKeys(t *testing.T) {
	var r Repository
	if r.OpenLimit() != 0 || r.FlowWindow() != "" || r.StaleAge() != "" || r.KaizenSettings() != (KaizenSettings{}) || r.KaizenSettings().RepeatCount() != 0 {
		t.Fatal("AC8: an undeclared key reads as a value")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	defaults := []*regexp.Regexp{
		regexp.MustCompile(`(?i)default\w*(open_?limit|stale_?age|flow_?window|kaizen|improvement)`),
		regexp.MustCompile(`(?i)(open_?limit|stale_?age|flow_?window|kaizen\w*|repeatcount)\s*(=|:=|:)\s*("\d+[dhm]"|\d+\b)`),
		regexp.MustCompile(`cmp\.Or\([^)]*(OpenLimit|FlowWindow|StaleAge|Kaizen|RepeatCount)`),
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "packs" || strings.HasPrefix(d.Name(), ".")) {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, string(filepath.Separator)+"internal"+string(filepath.Separator)) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, re := range defaults {
			if m := re.Find(data); m != nil {
				t.Errorf("AC8: %s holds a default: %s", path, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
