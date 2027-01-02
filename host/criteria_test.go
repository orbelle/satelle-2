package host

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestEachProgramGivesAVerdictOnEachCriterion(t *testing.T) {
	virtually(t, func(t *testing.T) {
		const secret = "shown-by-a-reader-4711"
		conceal(secret)
		w := newTrial(t)
		w.edit("workflows/factory.toml", "[depends]", "[criteria]\nmatch = '(?m)^- (AC\\d+):'\n\n[depends]")
		w.edit("workflows/factory.toml", "review = \"plan-review\"\n", "review = \"plan-review\"\ncriteria = true\n")
		git(t, w.Root, "commit", "--quiet", "--all", "-m", "Judge each criterion")
		w.apply()
		source, err := w.source()
		must(t, err)
		const both = `"criteria":{"AC1":{"verdict":"met","shown_by":"TestIt with ` + secret + `"},"AC2":{"verdict":"cannot tell","shown_by":"make it"}}`
		list := []engine.Criterion{{Name: "AC1", Verdict: engine.Met, Shown: "TestIt with " + hidden}, {Name: "AC2", Verdict: engine.CannotTell, Shown: "make it"}}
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
				asPart(t, program+" "+name, func(t *testing.T) {
					id := "sto_" + newUUID()
					must(t, w.Book.Create(id, engine.Created{Title: "a story", Text: "gives-planplan-review " + c.gives, Repository: "child"}, ann))
					_, err := w.made(t.Context(), id)
					must(t, err)
					agent := map[string]string{"claude": "coder", "grok": "reviewer", "agy": "planner"}[program]
					a := engine.Action{Item: id, Kind: engine.KindCold, Step: "plan", Gate: "plan-review", Agent: agent, Skill: "plan-review", Source: source, Session: newUUID(), Revision: w.revision(id), Criteria: c.asked}
					r := w.runner(w.cold).Run(t.Context(), a)
					if r.Verdict != c.verdict || !strings.Contains(r.Reason, c.reason) || !reflect.DeepEqual(r.Criteria, c.want) {
						t.Fatalf("%+v", r)
					}
					told := read(t, os.Getenv("STAGE"), "sessions/"+r.Session+".args")
					if program == "grok" {
						told = read(t, w.sessionDir(a.Session), "prompt.md")
					}
					if schema := (session{criteria: c.asked}).criteriaSchema(); strings.Contains(told, schema) != (c.asked != nil) {
						t.Errorf("asked for %q it is told %s", c.asked, told)
					}
				})
			}
		}
		raises := &engine.Raises{Workflows: []string{"delivery"}, Most: 3}
		for _, s := range []session{{}, {actions: true}, {actions: true, proposes: true}, {actions: true, raises: raises}, {branches: true, actions: true}, {answers: []string{"nothing", "work"}, actions: true, raises: raises}} {
			type object struct {
				Properties map[string]json.RawMessage
				Required   []string
				Additional *bool `json:"additionalProperties"`
			}
			var plain, whole, criteria, one object
			must(t, json.Unmarshal([]byte(s.schema()), &plain))
			s.criteria = []string{"AC1", `R "2"`}
			must(t, json.Unmarshal([]byte(s.schema()), &whole))
			must(t, json.Unmarshal(whole.Properties["criteria"], &criteria))
			must(t, json.Unmarshal(criteria.Properties["AC1"], &one))
			if !slices.Equal(whole.Required, append([]string{"criteria"}, plain.Required...)) || len(whole.Properties) != len(plain.Properties)+1 {
				t.Errorf("%+v requires %q, and without criteria %q", s, whole.Required, plain.Required)
			}
			for name, of := range plain.Properties {
				if string(whole.Properties[name]) != string(of) {
					t.Errorf("%s became %s", of, whole.Properties[name])
				}
			}
			if names := slices.Sorted(maps.Keys(criteria.Properties)); !slices.Equal(names, s.criteria) || !slices.Equal(criteria.Required, s.criteria) || criteria.Additional == nil || *criteria.Additional {
				t.Errorf("the criteria are %s", whole.Properties["criteria"])
			}
			if !slices.Equal(one.Required, []string{"verdict", "shown_by"}) || !strings.Contains(string(one.Properties["verdict"]), `["met","not met","cannot tell"]`) {
				t.Errorf("a criterion is %s", criteria.Properties["AC1"])
			}
		}
	})
}
