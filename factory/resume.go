package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const OpResume = "item.resume"

const (
	ResumeRounds         = "rounds"
	ResumeRebase         = "rebase"
	ResumeAbandoned      = "abandoned"
	ResumeInfrastructure = "infrastructure"
)

var ErrResume = errors.New("resume is refused")

type Resume struct {
	Why, Tip, Main string
	Rework         bool
}

func ResumeCause(it *Item) string {
	if it == nil || it.Hold == nil || it.Train != nil {
		return ""
	}
	return holdCause(it.Hold)
}

func holdCause(h *Hold) string {
	switch h.Obligation {
	case Parked, NotBuilt, LaunchFailed, Infrastructure:
		return ""
	case ResumeAbandoned:
		return ResumeAbandoned
	}
	var ev struct {
		Cause  string
		Failed []struct{ Kind string }
	}
	if json.Unmarshal([]byte(h.Evidence), &ev) != nil {
		return ""
	}
	switch ev.Cause {
	case ResumeRounds:
		for _, f := range ev.Failed {
			if f.Kind == "rebase" {
				return ResumeRebase
			}
		}
		return ResumeRounds
	case ResumeInfrastructure:
		return ResumeInfrastructure
	case ResumeProcess:
		return ResumeProcess
	case FaultHold:
		return FaultHold
	}
	return ""
}

func resumeRecovery(id, cause string) string {
	then := "then satelle resume " + id + " --why REASON (role orchestrator, or a person with role operator or owner; --return queues it at the station's declared return)"
	switch cause {
	case ResumeRebase:
		return "merge main into the story branch in its worktree, resolve the conflicts and push the branch, " + then
	case ResumeAbandoned:
		return "find why the sessions ended without satelle done (read each ended session's log with satelle show " + id + " --log EPOCH, which fetches it from the hub on any joined host; satelle show " + id + " lists the sessions and their epochs), " + then
	case ResumeProcess:
		return "the approval was refused for a process failure (satelle show " + id + "); run the stations again from the declared return with --return, " + then
	}
	return "fix the cause, " + then
}

func HoldRecovery(it *Item) string {
	if it == nil || it.Hold == nil {
		return ""
	}
	if it.HeldInInbox() {
		return it.Hold.Recovery
	}
	if cause := ResumeCause(it); cause != "" {
		return resumeRecovery(it.ID, cause)
	}
	return it.Hold.Recovery
}

func (f *Factory) Resume(actor, id string, r Resume) error {
	why := strings.TrimSpace(r.Why)
	return f.update(func(s *State) error {
		if it := s.Items[id]; it.HeldInInbox() {
			if why == "" {
				return fmt.Errorf("%w: a resume names why (--why REASON)", ErrResume)
			}
			return s.resumeInbox(actor, it, why)
		}
		if err := s.cleansUp(actor, "resume", id); err != nil {
			return fmt.Errorf("%w: %w", ErrResume, err)
		}
		if why == "" {
			return fmt.Errorf("%w: a resume names why (--why REASON)", ErrResume)
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Kind == "" || !active(it) || s.Policy == nil:
			return fmt.Errorf("%w: %s is not an active kernel item", ErrResume, id)
		case it.Lease != nil && it.Lease.Until > f.now().UnixMilli():
			return fmt.Errorf("%w: %s holds a live lease (epoch %d, %s); resume it once the lease ends", ErrResume, id, it.Lease.Epoch, it.Lease.Owner)
		case it.Hold == nil:
			return fmt.Errorf("%w: %s is not held", ErrResume, id)
		}
		h := it.Hold
		cause := ResumeCause(it)
		if cause == "" {
			return fmt.Errorf("%w: %s is held at %s for %s, which resume does not release; %s", ErrResume, id, h.Station, h.Obligation,
				cmpOr(h.Recovery, "its own recovery releases it"))
		}
		flow, ok := s.Policy.Workflow(it.Workflow)
		route := Route(flow)
		at := slices.Index(route, h.Station)
		if !ok || at < 0 {
			return fmt.Errorf("%w: %s is held at %s, which is not on %s's route", ErrResume, id, h.Station, it.Workflow)
		}
		to := h.Station
		if r.Rework {
			if flow.Stations[h.Station].Failure == "" {
				return fmt.Errorf("%w: station %s of %s declares no return, so %s resumes only there", ErrResume, h.Station, it.Workflow, id)
			}
			back, err := kernel.NextStation(it.Workflow, flow, h.Station, kernel.RouteFailure)
			if err != nil {
				return fmt.Errorf("%w: %w", ErrResume, err)
			}
			if i := slices.Index(route, back); i < 0 || i > at {
				return fmt.Errorf("%w: station %s returns to %s, which is not on %s's route up to it", ErrResume, h.Station, back, it.Workflow)
			}
			to = back
		}
		ev := map[string]any{"hold": h.Obligation, "cause": cause, "station": h.Station, "to": to,
			"person": actor, "why": why, "policy": s.Policy.Revision, "evidence": h.Evidence}
		if cause == ResumeRebase {
			if !revisionShape.MatchString(r.Tip) || !revisionShape.MatchString(r.Main) {
				return fmt.Errorf("%w: %s is held for a rebase conflict; it resumes only once its branch tip is found to merge cleanly with main", ErrResume, id)
			}
			if it.Git == nil || it.Git.Pending != "" {
				return fmt.Errorf("%w: %s has no confirmed story branch to resume from", ErrResume, id)
			}
			ev["tip"], ev["main"], ev["recorded"] = r.Tip, r.Main, it.Git.Pushed
			if it.Git.Pushed != r.Tip {
				it.Git.Pushed = r.Tip
				it.Revision, it.ApprovedBy = "", ""
			}
		}
		delete(it.Rejections, h.Station)
		delete(it.Rejections, to)
		if len(it.Rejections) == 0 {
			it.Rejections = nil
		}
		if to != h.Station {
			it.Revision, it.ApprovedBy = "", ""
		}
		it.Station, it.Hold, it.CheckWait, it.Lease = to, nil, nil, nil
		if it.Git != nil {
			it.Git.Presented = nil
		}
		s.record(actor, OpResume, id, to, mustJSON(ev))
		return nil
	})
}
