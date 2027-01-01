package pages

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	atWorkflows = "workflows"
	atTasks     = "tasks"
)

func workflowKey(name string) string { return "workflow-" + name }

func workflows(k *kept, _ *http.Request) (string, any, bool) {
	return "Workflows", plant{at: k.to(atWorkflows)}, true
}

func tasks(k *kept, _ *http.Request) (string, any, bool) {
	return "Tasks", plant{at: k.to(atTasks)}, true
}

func (k *kept) schedulesOf(name string) (all []string) {
	set := k.rules()
	for _, schedule := range slices.Sorted(maps.Keys(set.Schedules)) {
		if set.Schedules[schedule].Workflow == name {
			all = append(all, schedule)
		}
	}
	return all
}

func (k *kept) lastRun(name string) (last *engine.Run) {
	for _, schedule := range k.schedulesOf(name) {
		for _, of := range k.state.Schedules[schedule].Runs {
			if run := of.Last; run != nil && (last == nil || cmp.Or(run.Ended.Compare(last.Ended), cmp.Compare(run.Event, last.Event)) > 0) {
				last = run
			}
		}
	}
	return last
}

func (k *kept) isTask(name string) bool {
	for _, q := range k.rules().Queues {
		if q.Workflow == name {
			return true
		}
	}
	return len(k.schedulesOf(name)) != 0
}

func (k *kept) flows(tasks bool) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(k.rules().Workflows)), func(name string) bool { return k.isTask(name) != tasks })
}

func (k *kept) flowAt(key string) string {
	name, ok := strings.CutPrefix(key, workflowKey(""))
	if schedule, scheduled := strings.CutPrefix(key, scheduleKey("")); scheduled {
		name, ok = k.rules().Schedules[schedule].Workflow, true
	}
	if _, there := k.rules().Workflows[name]; !ok || !there {
		return ""
	}
	at := atWorkflows
	if k.isTask(name) {
		at = atTasks
	}
	return viewAt(at, workflowKey(name))
}

func (k *kept) startedBy(name string) string {
	set := k.rules()
	var all []string
	for _, r := range set.Rules.Rule {
		if r.Workflow != name {
			continue
		}
		var of []string
		for _, part := range [][2]string{{"category", r.Category}, {"tag", r.Tag}, {"repository", r.Repository}} {
			if part[1] != "" {
				of = append(of, part[0]+" "+part[1])
			}
		}
		all = append(all, cmp.Or(strings.Join(of, ", "), "any other story"))
	}
	if set.Rules.Default == name {
		all = append(all, "the default")
	}
	if set.Requests != nil && set.Requests.Workflow == name {
		all = append(all, "requests")
	}
	if set.Inbox != nil && set.Inbox.Workflow == name {
		all = append(all, "the inbox")
	}
	for _, queue := range slices.Sorted(maps.Keys(set.Queues)) {
		if set.Queues[queue].Workflow == name {
			all = append(all, "queue "+queue)
		}
	}
	for _, schedule := range k.schedulesOf(name) {
		all = append(all, "schedule "+schedule)
	}
	return cmp.Or(strings.Join(all, "; "), "no rule, queue or schedule names it")
}

func (p page) Flows() table {
	t := p.table("Workflows", "No workflow is applied.")
	t.Bare = true
	for _, name := range p.kept.flows(false) {
		r := p.row(cell{}, workflowKey(name), viewAt(atWorkflows, workflowKey(name)), name)
		r.tag("start", p.kept.startedBy(name))
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) Tasks() table {
	t, all := p.table("Tasks", "No queue or schedule starts a workflow."), p.Schedules()
	t.Measure, t.Bare = "Last run", true
	for _, name := range p.kept.flows(true) {
		r := p.row(cell{}, workflowKey(name), viewAt(atTasks, workflowKey(name)), name)
		r.tag("start", p.kept.startedBy(name))
		r.together(startedIn(all, name))
		if last := p.kept.lastRun(name); last != nil {
			r.Measure = []cell{{Text: last.Result()}, {Text: age(last.Ended.Sub(last.Began))}}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

type drawn struct{ Name, Who, Checks, Fail, Stuck string }

func (p page) showWorkflow(v *item, name string) {
	flow := p.kept.rules().Workflows[name]
	v.Schedules = p.planned(name)
	v.Title, v.Fields = name, []field{{Label: "Started by", Text: p.kept.startedBy(name)}}
	for _, at := range flow.Chain() {
		step := flow.Steps[at]
		d := drawn{Name: at, Fail: step.Fail}
		if !step.End && !step.Park {
			d.Stuck = cmp.Or(step.Stuck, flow.Stuck)
		}
		var who, checks []string
		for _, by := range [][2]string{{"agent", step.Agent}, {"script", step.Command}, {"person", step.Person}, {"waits in queue", step.Queue}} {
			if by[1] != "" {
				who = append(who, by[0]+" "+by[1])
			}
		}
		for _, check := range slices.Concat(append([][]string{step.BeforePush, step.Needs}, step.Gates...)...) {
			if !slices.Contains(checks, check) {
				checks = append(checks, check)
			}
		}
		d.Who, d.Checks = cmp.Or(strings.Join(who, ", "), "only checks"), strings.Join(checks, ", ")
		v.Drawing = append(v.Drawing, d)
	}
}
