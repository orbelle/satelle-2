package pages_test

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const workflows = home + "workflows"

func contentOf(body string) string { return "<h1" + between(body, "<h1", `<nav class="labels"`) }

func startsOf(body string) (all []string) {
	part := contentOf(body)
	for _, key := range entriesOf(part) {
		row := rowsOf(part)[key]
		all = append(all, words("<a"+between(row, "<a", "</a>"))+": "+words(between(row, `<div class="under"><div><span>`, "</span>")))
	}
	return all
}

type drawnStep struct{ name, who, checks, fail, stuck string }

func drawnOf(body string) (all []drawnStep, joints int) {
	flow := between(body, `<ol class="flow">`, "</ol>")
	for _, li := range strings.Split(flow, "<li>")[1:] {
		s := drawnStep{name: words("<b" + between(li, "<b", "</b>"))}
		for _, m := range regexp.MustCompile(`<span>([^<]*)</span>`).FindAllStringSubmatch(li, -1) {
			text := words(m[1])
			if rest, ok := strings.CutPrefix(text, "checks: "); ok {
				s.checks = rest
			} else if rest, ok := strings.CutPrefix(text, "on fail: "); ok {
				s.fail = rest
			} else if rest, ok := strings.CutPrefix(text, "on stuck: "); ok {
				s.stuck = rest
			} else {
				s.who += text
			}
		}
		all = append(all, s)
	}
	return all, strings.Count(flow, `class="joint"`)
}

func simple(name string) engine.Workflow {
	return engine.Workflow{Name: name, Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "broom", Pass: "swept"}, "swept": {End: true}}}
}

func TestEveryWorkflowIsListedOnceWithWhatStartsIt(t *testing.T) {
	t.Parallel()
	w := laid(t, func(set *engine.Set) {
		full(set)
		for _, name := range []string{"tagged", "both", "rest", "spare", "sweeping"} {
			set.Workflows[name] = simple(name)
		}
		set.Rules.Rule = append(set.Rules.Rule,
			engine.Rule{Tag: "mood:wet", Workflow: "tagged"},
			engine.Rule{Category: "verse", Tag: "long", Repository: "desk", Workflow: "both"},
			engine.Rule{Category: "prose", Workflow: "both"},
			engine.Rule{Category: "dust", Workflow: "sweeping"},
			engine.Rule{Workflow: "rest"})
		set.Schedules = map[string]engine.Schedule{"nightly": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnMachine, Repository: "desk"}}
	})
	opens := func(entry string) string {
		t.Helper()
		menu := viewsOf(w.page(home))
		i := slices.IndexFunc(menu, func(l link) bool { return l.text == entry })
		if i < 0 {
			t.Fatalf("the menu has no entry %s: %v", entry, menu)
		}
		body := w.page(menu[i].href)
		w.equal("the marked entry", markedOf(body), menu[i].href)
		if title := words("<h1" + between(body, "<h1", "</h1>")); title != entry {
			t.Errorf("the page of %s is called %q", entry, title)
		}
		return body
	}
	w.equal("the workflows", startsOf(opens("Workflows 7")),
		"both: category verse, tag long, repository desk; category prose",
		"custom: category custom",
		"essay: the default",
		"rest: any other story",
		"spare: no rule, queue or schedule names it",
		"tagged: tag mood:wet",
		"wish: requests; the inbox")
	w.equal("the tasks", startsOf(opens("Tasks 2")), "press: queue monday", "sweeping: category dust; schedule nightly")
}

func TestAnOpenedWorkflowDrawsTheWayOfAStoryThatPassesEverything(t *testing.T) {
	t.Parallel()
	w := laid(t, func(set *engine.Set) {
		essay := set.Workflows["essay"]
		essay.Stuck = "attic"
		inking := essay.Steps["inking"]
		inking.Needs, inking.Stuck, inking.Pass = []string{"worthy", "critic"}, "cellar", "setting"
		essay.Steps["inking"] = inking
		essay.Steps["setting"] = engine.Step{Command: "typeset", BeforePush: []string{"worthy"}, Pass: "reading", Fail: "mending"}
		essay.Steps["mending"] = engine.Step{Agent: "scribe", Skill: "ink", Pass: "setting"}
		essay.Steps["reading"] = engine.Step{Person: "patron", Pass: "shelf"}
		set.Workflows["essay"] = essay
	})
	body := w.page(w.itemOf(workflows, "workflow-essay"))
	got, joints := drawnOf(body)
	want := []drawnStep{
		{"porch", "only checks", "wall", "", "attic"},
		{"idea", "only checks", "worthy", "idea", "attic"},
		{"inking", "agent scribe", "worthy, critic, patron", "limbo", "cellar"},
		{"setting", "script typeset", "worthy", "mending", "attic"},
		{"reading", "person patron", "", "", "attic"},
		{"shelf", "waits in queue monday", "", "inking", "attic"},
		{"printed", "only checks", "", "", ""},
	}
	if !slices.Equal(got, want) {
		t.Errorf("the drawing is\n%q\nand not\n%q", got, want)
	}
	if joints != len(want)-1 {
		t.Errorf("%d steps are joined by %d lines", len(want), joints)
	}
}

func TestAnOpenedTaskDrawsItsWorkflow(t *testing.T) {
	t.Parallel()
	w := swept(t)
	for name, want := range map[string][]drawnStep{
		"sweeping": {{name: "sweep", who: "script sweep"}, {name: "swept", who: "only checks"}},
		"press":    {{name: "rolling", who: "script roll", fail: "pressed"}, {name: "pressed", who: "only checks"}},
	} {
		if got, joints := drawnOf(w.page(w.itemOf(tasks, "workflow-"+name))); !slices.Equal(got, want) || joints != 1 {
			t.Errorf("the task %s is drawn as %q with %d lines, and not %q", name, got, joints, want)
		}
	}
}

func TestTheWorkflowsLookTheSameWhateverRuns(t *testing.T) {
	t.Parallel()
	w := laid(t, nil)
	paths := []string{workflows, workflows + "/workflow-essay", tasks, tasks + "/workflow-press"}
	before := map[string]string{}
	for _, path := range paths {
		before[path] = contentOf(w.page(path))
	}
	for _, id := range []string{"sto_runs", "sto_queue", "sto_stopped"} {
		w.raise(id)
	}
	w.begun("sto_runs")
	w.queued("sto_queue")
	w.must(w.book.Move("sto_stopped", "attic", "", "no ink", patron))
	w.shows(home, "sto_runs", "sto_stopped")
	for _, path := range paths {
		content := contentOf(w.page(path))
		if content != before[path] {
			t.Errorf("%s changes with the stories:\n%s\nand before\n%s", path, content, before[path])
		}
		if control := regexp.MustCompile(`<(form|button|input|select|textarea)\b`).FindString(content); control != "" {
			t.Errorf("%s has a control %s", path, control)
		}
	}
}

func TestTheWorkflowsAreThoseOfTheVersionInForce(t *testing.T) {
	t.Parallel()
	w := laid(t, func(set *engine.Set) { set.Workflows["old"], set.Workflows["kept"] = simple("old"), simple("kept") })
	w.shows(workflows, "old", "kept")
	w.apply(func(set *engine.Set) {
		kept := simple("kept")
		kept.Steps["sweep"] = engine.Step{Command: "broom", Pass: "mop"}
		kept.Steps["mop"] = engine.Step{Agent: "scribe", Skill: "mop", Pass: "swept"}
		set.Workflows["new"], set.Workflows["kept"] = simple("new"), kept
	})
	w.equal("the rows", entriesOf(w.page(workflows)), "workflow-essay", "workflow-kept", "workflow-new")
	steps, _ := drawnOf(w.page(workflows + "/workflow-kept"))
	if want := []drawnStep{{name: "sweep", who: "script broom"}, {name: "mop", who: "agent scribe"}, {name: "swept", who: "only checks"}}; !slices.Equal(steps, want) {
		t.Errorf("the changed workflow is drawn as %q, and not %q", steps, want)
	}
	w.shows(workflows+"/workflow-old", "There is no such workflow here now.")
	if code := w.get(workflows + "/essay").Code; code != http.StatusNotFound {
		t.Errorf("an address that names no workflow answers %d", code)
	}
}

func TestALongWorkflowIsReadAt400PixelsWithoutScrollingSideways(t *testing.T) {
	t.Parallel()
	const steps = 45
	long := strings.Repeat("a-name-without-an-end-", 5)
	w := laid(t, func(set *engine.Set) {
		set.Gates[long+"gate"] = engine.Gate{Command: "wall"}
		flow := engine.Workflow{Name: "saga", Start: "part-1", Stuck: "aside", Steps: map[string]engine.Step{"aside": {Park: true}, fmt.Sprintf("part-%d", steps): {End: true}}}
		for i := 1; i < steps; i++ {
			step := engine.Step{Command: long + "script", Gates: [][]string{{long + "gate", "worthy"}}, Pass: fmt.Sprintf("part-%d", i+1), Fail: "part-1"}
			if i == 7 {
				step.Pass = long + "step"
				flow.Steps[long+"step"] = engine.Step{Agent: "scribe", Skill: "ink", Pass: "part-9", Fail: long + "step"}
			}
			if i != 8 {
				flow.Steps[fmt.Sprintf("part-%d", i)] = step
			}
		}
		set.Workflows["saga"] = flow
	})
	c, _ := w.chromium(home)
	w.chosen(c, originOf(c), workflows+"/workflow-saga", "light", 400)
	var at struct {
		Steps    int
		Sideways bool
		Bad      []string
	}
	c.Run(`(() => {
		const root = document.documentElement, flow = document.querySelector('.flow'), all = [...flow.querySelectorAll('.step')], bad = [];
		const box = e => e.getBoundingClientRect();
		const walk = document.createTreeWalker(flow, NodeFilter.SHOW_TEXT);
		while (walk.nextNode()) {
			if (!walk.currentNode.data.trim()) continue;
			const range = document.createRange();
			range.selectNodeContents(walk.currentNode);
			const r = range.getBoundingClientRect();
			if (!r.width || r.left < 0 || r.right > 400) bad.push('outside: ' + walk.currentNode.data);
		}
		all.slice(1).forEach((e, i) => {
			const above = box(all[i]), here = box(e), joint = e.parentElement.querySelector('.joint'), j = joint && box(joint);
			if (here.top < above.bottom) bad.push('not below: ' + e.innerText);
			if (!j || !j.height || j.top < above.bottom - 1 || j.bottom > here.top + 1 || getComputedStyle(joint).stroke === 'none') bad.push('not joined: ' + e.innerText);
		});
		return {Steps: all.length, Sideways: root.scrollWidth > innerWidth || flow.scrollWidth > flow.clientWidth, Bad: bad};
	})()`, &at)
	if at.Steps != steps || at.Sideways || len(at.Bad) != 0 {
		t.Errorf("the drawing at 400 pixels: %+v", at)
	}
}
