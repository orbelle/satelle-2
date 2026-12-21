// Package intake runs the fields-only check of a story's start station at
// story new (SPEC 11) on a data-only hub: no control checkout, no member
// command and no Git. It is shared by the satelle binary (through gate) and
// by satelle-server, which may not import gate (SPEC 17.1, Appendix J).
package intake

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// Run presents a fields-only start station before a worktree exists, using
// only the applied declarations the snapshot carries. An item that is not
// at such a station is left alone. Work requiring a performer, an action or
// a command is the driver's.
func Run(ctx context.Context, f *factory.Factory, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The head as this process already holds it: the item and the applied
	// policy are read, nothing is changed, and the checks are recorded
	// under a precondition the transaction checks against its own state.
	s, err := f.Viewed()
	if err != nil {
		return err
	}
	it := s.Items[id]
	if it == nil || it.Station == "" || it.Done || it.Cancelled || it.Lease != nil || it.Hold != nil || s.Policy == nil {
		return nil
	}
	flow := s.Policy.Workflows[it.Workflow]
	st := flow.Stations[it.Station]
	if !FieldsOnly(flow, it.Station) {
		return nil
	}
	if st.Command != "" || st.Next == "" {
		return errors.New(it.Station + " is not a checks-only station")
	}
	if it.Revision != "" {
		return errors.New("presented revision changed")
	}
	if Waits(s, it, f.Now()) {
		return nil
	}
	if s.Policy.Gates == nil {
		return errors.New("applied snapshot lacks gate definitions; apply a new policy revision")
	}
	mode := kernel.Mode(s.Policy.Mode)
	type check struct {
		name  string
		def   kernel.Gate
		shape *kernel.Shape
	}
	checks := make([]check, 0, len(st.Gates))
	for _, name := range st.Gates {
		g := s.Policy.Gates[name]
		if g.Kind == kernel.AssessKind {
			checks = append(checks, check{name: name, def: g})
			continue
		}
		if g.Builtin != "fields" {
			return nil
		}
		c := check{name: name, def: g}
		if g.Shape {
			sh, ok := s.Policy.Shapes[it.Kind]
			if !ok {
				return errors.New(name + ": kind " + it.Kind + " declares no shape")
			}
			c.shape = &sh
		}
		if g.Kind != "check" {
			return errors.New(name + " is not a check")
		}
		if g.Timeout != "" {
			if d, err := time.ParseDuration(g.Timeout); err != nil || d <= 0 {
				return errors.New(name + ": invalid timeout " + g.Timeout)
			}
		}
		checks = append(checks, c)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	seed := factory.CheckResult{Kind: "check", Policy: s.Policy.Revision, Result: "pass"}
	results := make([]factory.CheckResult, 0, len(checks))
	for _, c := range checks {
		r := seed
		r.Mode = kernel.EffectiveMode(mode, flow.Mode, st.Mode, c.def.Mode)
		r.Gate, r.GateDigest = c.name, Digest(c.name, c.def, "", kernel.Scope{}, c.shape)
		start := time.Now()
		var output []byte
		if c.def.Kind == kernel.AssessKind {
			output = Assessed(&r, it)
		} else {
			output = Fields(&r, c.def, c.shape, it)
		}
		r.MS = time.Since(start).Milliseconds()
		sum, err := f.PutBlob(output)
		if err != nil {
			return err
		}
		r.Output = sum
		CitedOnly(&r, it)
		results = append(results, r)
	}
	if len(results) == 0 {
		return nil
	}
	return f.RecordChecks(s, id, results)
}

func Waits(s *factory.State, it *factory.Item, now time.Time) bool {
	return s.DependencyBlocked(it) || s.Policy != nil && factory.NoHostHasProgramsCause(it.Member, s.Policy.Needs[it.Member], s.Hosts(now.UnixMilli())) != ""
}

// FieldsOnly reports whether station at is a start station that an intake
// check may present: unperformed, without a worktree, action, wait or
// outputs, and with gates.
func FieldsOnly(flow kernel.Flow, at string) bool {
	return factory.FieldsOnlyStart(flow, at)
}

// Digest is a check's gate digest: what the gate resolves to, not just the
// command's symbolic name.
func Digest(name string, def kernel.Gate, command string, scope kernel.Scope, shape *kernel.Shape) string {
	b, _ := json.Marshal([]any{name, def, command, scope, shape})
	return factory.BlobDigest(b)
}

// Fields evaluates a fields gate on the item, rejecting r with a finding
// that cites the failing criteria, and returns the check's output.
func Fields(r *factory.CheckResult, def kernel.Gate, shape *kernel.Shape, it *factory.Item) []byte {
	values := it.FieldValues()
	checks := slices.Clone(def.Fields)
	if shape != nil {
		checks = append(checks, shape.Checks(values)...)
	}
	if err := kernel.CheckFields(checks, values); err != nil {
		Reject(r, 1, "fields", err.Error())
		r.Findings[0].Criteria = failedCriteria(checks, values)
		return []byte(err.Error())
	}
	return nil
}

func Assessed(r *factory.CheckResult, it *factory.Item) []byte {
	r.Kind = kernel.AssessKind
	out, ok := factory.AssessedOutput(it)
	if !ok {
		r.Result, r.Cause, r.Exit = "wait", factory.CauseAssessment, -1
	}
	return out
}

// Reject marks r rejected with one finding of class when it has none.
func Reject(r *factory.CheckResult, exit int, class, text string) {
	r.Result, r.Exit = "reject", exit
	if len(r.Findings) == 0 {
		r.Findings = []factory.Finding{{ID: r.Gate + ":" + class, Text: text}}
	}
}

// CitedOnly keeps the criteria a finding cites only where the item has them:
// a check's output may name criteria that do not exist.
func CitedOnly(r *factory.CheckResult, it *factory.Item) {
	for i := range r.Findings {
		var kept []string
		for _, id := range r.Findings[i].Criteria {
			if it.HasCriterion(id) {
				kept = append(kept, id)
			}
		}
		r.Findings[i].Criteria = kept
	}
}

// failedCriteria names the criteria (AC1 ...) whose own predicates fail, so
// the finding cites them.
func failedCriteria(checks []kernel.Check, values map[string]string) []string {
	var out []string
	for _, ch := range checks {
		if kernel.IsCriterionID(ch.Field) && !slices.Contains(out, ch.Field) && kernel.CheckFields([]kernel.Check{ch}, values) != nil {
			out = append(out, ch.Field)
		}
	}
	return out
}
