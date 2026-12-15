package factory

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

func (cfg Config) flowFor(repo string) kernel.Flow {
	if cfg.Substrate == Workflows {
		return cfg.Workflows[repo]
	}
	return cfg.Flow
}

// Repository workflows use the common ledger and worker protocol, but have
// no dependency on a forge, delivery actions, a review role or a goal.
func validateWorkflows(s *State) error {
	cfg := s.Config
	if len(cfg.Workflows) == 0 {
		return errors.New("config.Workflows: declare a workflow for each participating repository")
	}
	if !reflect.DeepEqual(cfg.Flow, kernel.Flow{}) || cfg.Own != "" || len(cfg.Repositories)+len(cfg.Policies)+len(cfg.Delivery) != 0 ||
		len(s.Goals)+len(s.Candidates)+len(s.Requests) != 0 {
		return errors.New("repository workflows cannot silently inherit delivery settings or records")
	}
	for repo, flow := range cfg.Workflows {
		if strings.TrimSpace(repo) == "" {
			return errors.New("config.Workflows: a repository identifier is required")
		}
		file := fmt.Sprintf("config.Workflows[%q]", repo)
		if err := kernel.Validate(file, flow); err != nil {
			return err
		}
		if flow.Stations[flow.Start].Next == "" {
			return fmt.Errorf("%s: start must lead to at least one other station", file)
		}
		for name, st := range flow.Stations {
			if st.Next != "" && strings.TrimSpace(st.Role) == "" {
				return fmt.Errorf("%s.Stations[%q]: declare who may perform this step", file, name)
			}
			if st.Failure != "" {
				stop := flow.Stations[st.Failure]
				if stop.Next != "" || stop.Failure != "" || len(stop.Checks) != 0 || stop.Role != "" || len(stop.Tools) != 0 {
					return fmt.Errorf("%s.Stations[%q]: failure must lead to a passive stop, not executable work", file, name)
				}
			}
		}
	}
	for id, it := range s.Items {
		if it == nil || id == "" || it.ID != id {
			return fmt.Errorf("invalid item %q", id)
		}
		flow := cfg.Workflows[it.Repo]
		if _, ok := flow.Stations[it.Station]; !ok || digest(flow) != it.WorkflowScope {
			return fmt.Errorf("item %s: missing or stale workflow for %q", id, it.Repo)
		}
	}
	return nil
}

// A configuration change may not rewrite the meaning of completed steps.
// Fence changed assignments, retaining the original evidence and any stop.
func configureWorkflows(s *State, actor string, cfg Config) error {
	for _, it := range s.Items {
		flow, old := cfg.Workflows[it.Repo], s.Config.Workflows[it.Repo]
		if reflect.DeepEqual(flow, old) {
			continue
		}
		at := flow.Start
		for _, name := range it.Completed {
			if at != name || !reflect.DeepEqual(old.Stations[name], flow.Stations[name]) {
				return fmt.Errorf("item %s: cannot replace completed station %q; use a new workflow version", it.ID, name)
			}
			at = flow.Stations[name].Next
		}
		st, ok := flow.Stations[at]
		if !ok || at != it.Station || (old.Stations[at].Next == "") != (st.Next == "") {
			return fmt.Errorf("item %s: cannot remove or bypass current station %q", it.ID, it.Station)
		}
		if st.Next == "" && !reflect.DeepEqual(old.Stations[at], st) {
			return fmt.Errorf("item %s: cannot replace terminal evidence", it.ID)
		}
		it.WorkflowScope, it.Lease = digest(flow), nil
		if it.Hold != nil {
			it.Hold.Role = st.Role
		}
	}
	s.Config = cfg
	s.record(actor, "configure", cfg.Name, "", digest(cfg))
	return nil
}

func workflowReady(s *State, it *Item) error {
	flow := s.Config.Workflows[it.Repo]
	for _, name := range it.Completed {
		if err := kernel.CheckFields(flow.Stations[name].Checks, it.Fields); err != nil {
			return fmt.Errorf("previous station %s: %w", name, err)
		}
	}
	return kernel.CheckFields(flow.Stations[it.Station].Checks, it.Fields)
}

func workflowHold(s *State, actor string, it *Item, why, evidence string) (Result, error) {
	st := s.Config.Workflows[it.Repo].Stations[it.Station]
	it.Hold = &Hold{Station: it.Station, Obligation: why, Evidence: evidence, Role: st.Role,
		Recovery: "correct the cause and resume at this station"}
	if st.Failure != "" {
		it.Hold.Route = st.Failure
	}
	s.record(actor, "hold", it.ID, it.Station, evidence)
	return Result{ID: it.ID, Item: it}, blocked(fmt.Errorf("item %s held at %s: %s", it.ID, it.Station, evidence))
}

func workflowCommand(s *State, actor string, c Command) (Result, error) {
	if len(c.Files) != 0 || c.Revision != "" {
		return Result{}, errors.New("repository workflow steps accept fields and evidence, not delivery revisions")
	}
	it := s.Items[c.ID]
	if c.Op == "submit" {
		flow, ok := s.Config.Workflows[c.Repo]
		if !ok || it != nil || strings.TrimSpace(c.ID) == "" {
			return Result{}, errors.New("submit requires a declared repository and a new item ID")
		}
		it = &Item{ID: c.ID, Repo: c.Repo, Station: flow.Start, WorkflowScope: digest(flow)}
	} else if it == nil || it.Cancelled || c.Repo != "" && c.Repo != it.Repo {
		return Result{}, errors.New("missing, cancelled or mismatched assignment")
	}
	if c.Op == "cancel" {
		if err := kernel.Require(s.Authority, actor, "admin"); err != nil {
			return Result{}, err
		}
		it.Cancelled = true
		s.record(actor, c.Op, it.ID, it.Station, c.Evidence)
		return Result{ID: it.ID, Item: it}, nil
	}
	flow := s.Config.Workflows[it.Repo]
	st := flow.Stations[it.Station]
	if st.Next == "" {
		return Result{}, errors.New("terminal station cannot perform work")
	}
	if err := kernel.Require(s.Authority, actor, st.Role); err != nil {
		return Result{}, err
	}
	if (it.Hold != nil) != (c.Op == "resume") {
		return Result{}, errors.New("only held work can resume; held work cannot advance")
	}
	switch c.Op {
	case "submit":
		s.Items[c.ID] = it
		s.record(actor, "submit", it.ID, it.Station, digest(c.Fields))
	case "fault":
		if strings.TrimSpace(c.Evidence) == "" {
			return Result{}, errors.New("fault requires evidence")
		}
		return workflowHold(s, actor, it, "fault", c.Evidence)
	case "advance":
		if c.Station != it.Station {
			return Result{}, fmt.Errorf("expected current station %q", it.Station)
		}
	case "resume":
		if it.Hold.Obligation == "fault" && strings.TrimSpace(c.Evidence) == "" {
			return Result{}, errors.New("resume requires evidence of fault correction")
		}
	default:
		return Result{}, errors.New("unsupported workflow command")
	}
	it.Fields = mergeStoryFields(it.Fields, c.Fields)
	if c.Op == "resume" && it.Hold.Obligation == "terminal" {
		// A failed correction must not replace the original stop with a
		// weaker one, even if the correction breaks an earlier obligation.
		if err := workflowReady(s, it); err != nil {
			return Result{}, err
		}
		if terminal := flow.Stations[st.Next]; terminal.Next == "" {
			if err := kernel.CheckFields(terminal.Checks, it.Fields); err != nil {
				return Result{}, fmt.Errorf("terminal gate: %w", err)
			}
		}
	} else if err := workflowReady(s, it); err != nil {
		return workflowHold(s, actor, it, "fields", err.Error())
	}
	it.Hold = nil
	if c.Op == "resume" {
		s.record(actor, "resume", it.ID, it.Station, c.Evidence)
	}
	if c.Op == "advance" {
		next, err := kernel.NextStation("config.Workflows", flow, it.Station, kernel.RouteNormal)
		if err != nil {
			return Result{}, err
		}
		if terminal := flow.Stations[next]; terminal.Next == "" {
			if err := kernel.CheckFields(terminal.Checks, it.Fields); err != nil {
				return workflowHold(s, actor, it, "terminal", err.Error())
			}
		}
		s.record(actor, "advance", it.ID, it.Station, c.Evidence)
		it.Completed = append(it.Completed, it.Station)
		it.Station = next
		if err := workflowReady(s, it); err != nil {
			return workflowHold(s, actor, it, "fields", err.Error())
		}
	}
	return Result{ID: it.ID, Item: it, Message: it.Station}, nil
}
