package factory_test

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestEachProgramGivesAVerdictOnEachCriterion(t *testing.T) {
	const secret = "shown-by-a-reader-4711"
	factory.Conceal(secret)
	w := hosttest.NewTrial(t)
	w.Edit("workflows/factory.toml", "[depends]", "[criteria]\nmatch = '(?m)^- (AC\\d+):'\n\n[depends]")
	w.Edit("workflows/factory.toml", "review = \"plan-review\"\n", "review = \"plan-review\"\ncriteria = true\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "-m", "Judge each criterion")
	w.ApplyNow()
	source, err := w.Source()
	hosttest.Must(t, err)
	const both = `"criteria":{"AC1":{"verdict":"met","shown_by":"TestIt with ` + secret + `"},"AC2":{"verdict":"cannot tell","shown_by":"make it"}}`
	list := []engine.Criterion{{Name: "AC1", Verdict: engine.Met, Shown: "TestIt with " + factory.Hidden}, {Name: "AC2", Verdict: engine.CannotTell, Shown: "make it"}}
	for _, program := range []string{"claude", "grok", "agy"} {
		for name, c := range map[string]struct {
			gives   string
			asked   []string
			verdict engine.Verdict
			reason  string
			want    []engine.Criterion
		}{
			"on both":            {both, []string{"AC1", "AC2"}, engine.Passed, "plan-review finds nothing wrong", list},
			"one of them twice":  {`"criteria":{"AC1":{"verdict":"met","shown_by":"a"},"AC1":{"verdict":"not met","shown_by":"b"}}`, []string{"AC1"}, engine.Passed, "plan-review finds nothing wrong", []engine.Criterion{{Name: "AC1", Verdict: engine.Met, Shown: "a"}, {Name: "AC1", Verdict: engine.NotMet, Shown: "b"}}},
			"that are no object": {`"criteria":["AC1"]`, []string{"AC1"}, engine.Cannot, "criteria of the answer cannot be read", nil},
			"that are no words":  {`"criteria":{"AC1":"met"}`, []string{"AC1"}, engine.Cannot, "criteria of the answer cannot be read", nil},
			"asked for none":     {both, nil, engine.Passed, "plan-review finds nothing wrong", nil},
		} {
			t.Run(program+" "+name, func(t *testing.T) {
				testutil.Beside(t)
				id := "sto_" + factory.NewUUID()
				hosttest.Must(t, w.Book.Create(id, engine.Created{Title: "a story", Text: "gives-planplan-review " + c.gives, Repository: "child"}, hosttest.Ann))
				_, err := w.Made(t.Context(), id)
				hosttest.Must(t, err)
				agent := map[string]string{"claude": "coder", "grok": "reviewer", "agy": "planner"}[program]
				a := engine.Action{Item: id, Kind: engine.KindCold, Step: "plan", Gate: "plan-review", Agent: agent, Skill: "plan-review", Source: source, Session: factory.NewUUID(), Revision: w.RevisionOf(id), Criteria: c.asked}
				r := w.Runner(w.Cold).Run(t.Context(), a)
				if r.Verdict != c.verdict || !strings.Contains(r.Reason, c.reason) || !reflect.DeepEqual(r.Criteria, c.want) {
					t.Fatalf("%+v", r)
				}
				told := hosttest.Read(t, os.Getenv("STAGE"), "sessions/"+r.Session+".args")
				if program == "grok" {
					told = hosttest.Read(t, w.SessionDir(a.Session), "prompt.md")
				}
				if schema := (factory.AgentSession{Criteria: c.asked}).CriteriaSchema(); strings.Contains(told, schema) != (c.asked != nil) {
					t.Errorf("asked for %q it is told %s", c.asked, told)
				}
			})
		}
	}
	raises := &engine.Raises{Workflows: []string{"delivery"}, Most: 3}
	for _, s := range []factory.AgentSession{{}, {Actions: true}, {Actions: true, Proposes: true}, {Actions: true, Raises: raises}, {Branches: true, Actions: true}, {Answers: []string{"nothing", "work"}, Actions: true, Raises: raises}} {
		type object struct {
			Properties map[string]json.RawMessage
			Required   []string
			Additional *bool `json:"additionalProperties"`
		}
		var plain, whole, criteria, one object
		hosttest.Must(t, json.Unmarshal([]byte(s.Schema()), &plain))
		s.Criteria = []string{"AC1", `R "2"`}
		hosttest.Must(t, json.Unmarshal([]byte(s.Schema()), &whole))
		hosttest.Must(t, json.Unmarshal(whole.Properties["criteria"], &criteria))
		hosttest.Must(t, json.Unmarshal(criteria.Properties["AC1"], &one))
		if !slices.Equal(whole.Required, append([]string{"criteria"}, plain.Required...)) || len(whole.Properties) != len(plain.Properties)+1 {
			t.Errorf("%+v requires %q, and without criteria %q", s, whole.Required, plain.Required)
		}
		for name, of := range plain.Properties {
			if string(whole.Properties[name]) != string(of) {
				t.Errorf("%s became %s", of, whole.Properties[name])
			}
		}
		if names := slices.Sorted(maps.Keys(criteria.Properties)); !slices.Equal(names, s.Criteria) || !slices.Equal(criteria.Required, s.Criteria) || criteria.Additional == nil || *criteria.Additional {
			t.Errorf("the criteria are %s", whole.Properties["criteria"])
		}
		if !slices.Equal(one.Required, []string{"verdict", "shown_by"}) || !strings.Contains(string(one.Properties["verdict"]), `["met","not met","cannot tell"]`) {
			t.Errorf("a criterion is %s", criteria.Properties["AC1"])
		}
	}
}
