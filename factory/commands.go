package factory

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// DefaultAuthority is for a disposable factory. Real deployments supply their
// own principals at creation, outside the workflow editor's control.
func DefaultAuthority() kernel.Authority {
	a := kernel.Authority{"operator": {Roles: []string{"operator", "admin"}, Person: true}}
	for _, role := range []string{"worker", "reviewer", "scheduler", "tester", "publisher", "evaluator"} {
		a[role] = kernel.Principal{Roles: []string{role}}
	}
	a["worker2"], a["worker3"], a["reviewer2"] = a["worker"], a["worker"], a["reviewer"]
	return a
}

func verifyBindings(old, cfg Config) error {
	for repo, path := range cfg.Repositories {
		if path == old.Repositories[repo] && path != "" && !(repo == cfg.Own && old.Own != cfg.Own) {
			continue
		}
		if err := realForge(path); err != nil {
			return fmt.Errorf("verify repository %q: %w", repo, err)
		}
	}
	return nil
}

func (f *Factory) Configure(actor string, cfg Config) error {
	return f.update(func(s *State) error {
		if s.Blank {
			return ErrBlank
		}
		if err := kernel.Require(s.Authority, actor, "admin"); err != nil {
			return err
		}
		if cfg.Name != s.Config.Name {
			return errors.New("cannot change factory identity")
		}
		if cfg.Substrate != s.Config.Substrate && !(s.Config.Substrate == "" && cfg.Substrate == Delivery) {
			return errors.New("cannot change the commissioned substrate")
		}
		if cfg.Substrate == Workflows {
			return configureWorkflows(s, actor, cfg)
		}
		if err := verifyBindings(s.Config, cfg); err != nil {
			return err
		}
		old := *s
		s.Config = cfg
		for _, it := range s.Items {
			if it.Cancelled || storyScope(&old, it) == storyScope(s, it) {
				continue
			}
			it.Lease = nil
			// A terminal station cannot be claimed to discover that its
			// approval is stale. Reopen the first invalid proof explicitly.
			if it.ApprovedBy != "" && it.Hold == nil {
				for i, station := range it.Completed {
					if old.Config.Flow.Stations[station].Action == "unit" {
						it.Station, it.Completed = station, it.Completed[:i]
						it.Proposal, it.UnitRevision, it.UnitEvidence = "", "", ""
						clearStoryApproval(it)
						it.Hold = &Hold{Station: station, Obligation: "workflow", Evidence: "governing configuration changed",
							Role: cfg.Flow.Stations[station].Role, Recovery: "resume and repeat unit, proposal and approval"}
						s.record(actor, "hold", it.ID, station, it.Hold.Evidence)
						break
					}
				}
			}
		}
		s.record(actor, "configure", cfg.Name, "", digest(cfg))
		invalidateDelivery(s, actor, "")
		return nil
	})
}

func (f *Factory) Do(actor string, c Command) (Result, error) {
	autoGoal := ""
	if c.Op == "dispatch" || c.Op == "hook" {
		s, err := f.Snapshot()
		if err != nil {
			return Result{}, err
		}
		if s.Blank {
			return Result{}, ErrBlank
		}
		if c.Op == "hook" {
			return guardAgent(s, actor, c, time.Now().UnixMilli())
		}
		if s.Config.Substrate == Workflows {
			return Result{}, ErrDeliveryOnly
		}
		autoGoal = c.ID
		c, err = nextDelivery(s, actor, autoGoal)
		if err != nil {
			return Result{}, err
		}
	}
	if c.Op == "integrate" || c.Op == "validate" {
		return f.runChecks(actor, c, autoGoal)
	}
	var r Result
	err := f.update(func(s *State) error {
		if s.Blank {
			return ErrBlank
		}
		if _, ok := s.Authority[actor]; !ok || actor == "" {
			return errors.New("unknown actor")
		}
		var err error
		custom := s.Config.Substrate == Workflows
		switch c.Op {
		case "claim", "renew":
			r, err = lease(s, actor, c, time.Now().UnixMilli())
		case "rework":
			if custom {
				return ErrDeliveryOnly
			}
			it := s.Items[c.ID]
			if !approved(s, it) || c.Revision != it.Revision || strings.TrimSpace(c.Evidence) == "" {
				return errors.New("rework requires an approved revision and evidence for the requested change")
			}
			if kernel.Require(s.Authority, actor, "admin") != nil && kernel.Require(s.Authority, actor, "evaluator") != nil {
				return errors.New("rework requires an evaluator or admin")
			}
			if err := rewindStoryToCode(s, it); err != nil {
				return err
			}
			it.Lease = nil
			s.record(actor, "rework", it.ID, it.Station, c.Evidence)
			r = Result{ID: it.ID, Item: it}
		case "submit", "advance", "fault", "resume", "cancel":
			it := s.Items[c.ID]
			if c.Op != "submit" && c.Op != "cancel" {
				if err := fence(it, actor, c.Epoch, time.Now().UnixMilli()); err != nil {
					return err
				}
			}
			if custom {
				r, err = workflowCommand(s, actor, c)
			} else {
				r, err = f.story(s, actor, c)
			}
			var stop refusal
			if it != nil && (err == nil || errors.As(err, &stop)) {
				it.Lease = nil
			}
		case "resolve", "answer", "consume":
			if custom {
				return ErrDeliveryOnly
			}
			r, err = f.decision(s, actor, c)
		case "build", "release", "goal", "close":
			if custom {
				return ErrDeliveryOnly
			}
			if c.Op != "goal" {
				if err := authorizeDelivery(s, actor, c, autoGoal); err != nil {
					return err
				}
			}
			r, err = f.delivery(s, actor, c)
		default:
			return fmt.Errorf("unknown operation %q", c.Op)
		}
		if !custom && err == nil && (c.Op == "rework" || c.Op == "cancel") {
			invalidateDelivery(s, actor, c.ID)
		}
		return err
	})
	return r, err
}

var ErrIdle = errors.New("no eligible work")
var ErrBlank = errors.New("blank installation: commission a substrate and independent authority first")
var ErrDeliveryOnly = errors.New("operation requires the delivery substrate")

func fence(it *Item, actor string, epoch uint64, now int64) error {
	if it == nil {
		return errors.New("no such item")
	}
	l := it.Lease
	if l == nil && epoch == 0 {
		return nil // synchronous single-station command
	}
	if l == nil || l.Owner != actor || epoch != l.Epoch || now >= l.Until {
		return errors.New("missing, expired or stale lease; claim current work")
	}
	return nil
}

func lease(s *State, actor string, c Command, now int64) (Result, error) {
	if s.Authority[actor].Person {
		return Result{}, errors.New("personal authority cannot be used by a pool worker")
	}
	seconds := int64(s.Config.LeaseSeconds)
	if seconds == 0 {
		seconds = 300
	}
	if c.Op == "renew" {
		it := s.Items[c.ID]
		if err := fence(it, actor, c.Epoch, now); err != nil {
			return Result{}, err
		}
		if it.Lease == nil {
			return Result{}, errors.New("no lease to renew")
		}
		it.Lease.Until = now + 1000*seconds
		s.record(actor, "renew", it.ID, it.Station, fmt.Sprint(it.Epoch))
		return Result{ID: it.ID, Item: it, LeaseSeconds: seconds}, nil
	}
	// Prefer less often dispatched work; ties are stable across restarts.
	var next *Item
	for id, it := range s.Items {
		if c.ID != "" && c.ID != id || c.Repo != "" && c.Repo != it.Repo ||
			c.Station != "" && c.Station != it.Station || it.Cancelled || it.Hold != nil ||
			it.Lease != nil && it.Lease.Until > now {
			continue
		}
		st := s.Config.flowFor(it.Repo).Stations[it.Station]
		if st.Next == "" || kernel.Require(s.Authority, actor, st.Role) != nil ||
			s.Config.Substrate != Workflows && st.Action == "approve" && it.Performer == actor {
			continue
		}
		if next == nil || it.Epoch < next.Epoch || it.Epoch == next.Epoch && it.ID < next.ID {
			next = it
		}
	}
	if next == nil {
		return Result{}, ErrIdle
	}
	next.Lease = nil
	if s.Config.Substrate == Workflows {
		if err := workflowReady(s, next); err != nil {
			return workflowHold(s, actor, next, "fields", err.Error())
		}
	} else if err := storyReady(s, next); err != nil {
		return storyHold(s, actor, next, "commission", err.Error(), "admin", "correct the repository declaration and resume")
	} else if next.WorkflowScope != storyScope(s, next) {
		return storyHold(s, actor, next, "workflow", "workflow changed before assignment",
			s.Config.Flow.Stations[next.Station].Role, "recheck obligations and resume")
	}
	next.Epoch++
	next.Lease = &Lease{Owner: actor, Epoch: next.Epoch, Until: now + 1000*seconds}
	s.record(actor, "claim", next.ID, next.Station, fmt.Sprint(next.Epoch))
	return Result{ID: next.ID, Item: next, LeaseSeconds: seconds}, nil
}
