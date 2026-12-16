package factory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// ExecRunner selects a trusted, host-installed adapter, never a command from
// an item or HTTP client. The adapter is responsible for workload isolation.
func ExecRunner(path string) Runner { return executable(path) }

type executable string

func (e executable) Identity() string {
	file, err := os.Open(string(e))
	if err != nil {
		return ""
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return ""
	}
	return digest([]any{e, hash.Sum(nil)})
}

func (e executable) Run(input RunInput) (RunResult, error) {
	if !filepath.IsAbs(string(e)) {
		return RunResult{}, errors.New("runner path must be absolute")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	data, err := json.Marshal(input)
	if err != nil {
		return RunResult{}, err
	}
	cmd := exec.CommandContext(ctx, string(e))
	cmd.Dir = input.Directory
	cmd.Stdin = bytes.NewReader(data)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil {
		return RunResult{}, fmt.Errorf("runner unavailable: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	var result RunResult
	if err := dec.Decode(&result); err != nil {
		return RunResult{}, fmt.Errorf("invalid runner output: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF || result.Evidence == "" {
		return RunResult{}, errors.New("expected one JSON result with evidence")
	}
	return result, nil
}

var errChanged = errors.New("check inputs changed; retry against current candidate")

// Never hold the write lock across an external check. Compare the exact read
// set at commit, including current approval artifacts, then apply only that
// candidate's outcome. Unrelated work can proceed during long test runs.
func (f *Factory) runChecks(actor string, c Command, autoGoal string) (Result, error) {
	id := c.ID
	if c.Op == "validate" {
		id = c.Revision
	}
	// Revoke the previous verdict before running. A crash must leave the
	// candidate blocked, and a late result cannot win over a newer attempt.
	var s *State
	err := f.update(func(current *State) error {
		s = nil // a stale-head retry starts over (transact)
		if err := authorizeDelivery(current, actor, c, autoGoal); err != nil {
			return err
		}
		s = current
		if c.Op == "validate" {
			if err := f.beforeValidate(s, actor, c); err != nil {
				return err
			}
			g := s.Goals[c.ID]
			g.Attempt, g.Candidate, g.Validation, g.Closed = s.Sequence+1, id, nil, false
		} else {
			if err := f.beforeIntegrate(s, actor, c); err != nil {
				return err
			}
			candidate := s.Candidates[id]
			candidate.Attempt, candidate.Integration = s.Sequence+1, nil
			candidate.Hold = &Hold{Station: "integration", Obligation: "integration result pending",
				Role: "tester", Recovery: "if interrupted, run integrate again"}
			for _, g := range s.Goals {
				if g.Candidate == id {
					g.Candidate, g.Validation, g.Closed = "", nil, false
				}
			}
		}
		s.record(actor, c.Op+"-start", c.ID, "delivery", id)
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	seq, identity := s.Sequence, f.deliveryRunnerIdentity()
	candidateBefore := digest(s.Candidates[id])
	goalBefore := digest(s.Goals[c.ID])
	result, outcome := f.delivery(s, actor, c)
	var stop refusal
	if outcome != nil && !errors.As(outcome, &stop) {
		return Result{}, outcome
	}
	err = f.update(func(current *State) error {
		if current.Sequence < seq || identity != f.deliveryRunnerIdentity() || candidateBefore != digest(current.Candidates[id]) {
			return errChanged
		}
		if err := checkGate(current, actor, c.Op, autoGoal != ""); err != nil {
			return err
		}
		if _, err := deliveryCurrent(current, id); err != nil {
			return errChanged
		}
		// The commit takes its goal, candidate, items and events from a copy:
		// a stale-head retry must not shift an offset already added (transact).
		s, err := cloneState(s)
		if err != nil {
			return err
		}
		offset := current.Sequence - seq
		if c.Op == "validate" {
			if goalBefore != digest(current.Goals[c.ID]) {
				return errChanged
			}
			goal := s.Goals[c.ID]
			if goal.Validation != nil {
				goal.Validation.Sequence += offset
			}
			current.Goals[c.ID] = goal
		} else {
			candidate := s.Candidates[id]
			if candidate.Integration != nil {
				candidate.Integration.Sequence += offset
			}
			current.Candidates[id] = candidate
			for _, item := range candidate.Isolated {
				current.Items[item] = s.Items[item]
				invalidateDelivery(current, actor, item)
			}
		}
		for _, event := range s.Events[seq:] {
			current.append(event) // keeps attribution; renumbers and rechains
		}
		return outcome
	})
	return result, err
}
