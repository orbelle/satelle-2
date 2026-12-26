package pages

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"
)

const atWorkflows = "workflows"

func workflowKey(name string) string { return "workflow-" + name }

func workflows(k *kept, _ *http.Request) (string, any, bool) {
	return "Workflows and tasks", plant{at: k.to(atWorkflows)}, true
}

func (k *kept) isTask(name string) bool {
	set := k.rules()
	for _, q := range set.Queues {
		if q.Workflow == name {
			return true
		}
	}
	for _, s := range set.Schedules {
		if s.Workflow == name {
			return true
		}
	}
	return false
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
	for _, schedule := range slices.Sorted(maps.Keys(set.Schedules)) {
		if set.Schedules[schedule].Workflow == name {
			all = append(all, "schedule "+schedule)
		}
	}
	return cmp.Or(strings.Join(all, "; "), "no rule, queue or schedule names it")
}

func (p page) Flows() table { return p.flows("Workflows", "No workflow is applied.", false) }

func (p page) Tasks() table {
	return p.flows("Tasks", "No queue or schedule starts a workflow.", true)
}

func (p page) flows(title, empty string, tasks bool) table {
	t := p.table(title, empty, "Workflow", "Started by")
	t.Class = "flows"
	for _, name := range slices.Sorted(maps.Keys(p.kept.rules().Workflows)) {
		if p.kept.isTask(name) != tasks {
			continue
		}
		key := workflowKey(name)
		r := p.row(key, viewAt(atWorkflows, key), name)
		r.Cells = append(r.Cells, cell{Class: "starts", Text: p.kept.startedBy(name)})
		t.Rows = append(t.Rows, r)
	}
	return t
}

type drawn struct{ Name, Who, Checks, Fail, Stuck string }

func (p page) showWorkflow(v *item, name string) {
	flow := p.kept.rules().Workflows[name]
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
		for _, check := range slices.Concat(append([][]string{step.Needs}, step.Gates...)...) {
			if !slices.Contains(checks, check) {
				checks = append(checks, check)
			}
		}
		d.Who, d.Checks = cmp.Or(strings.Join(who, ", "), "only checks"), strings.Join(checks, ", ")
		v.Drawing = append(v.Drawing, d)
	}
}
