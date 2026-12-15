package factory

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	decisionStatusOpen      = "open"
	decisionStatusDelegated = "delegated"
	decisionStatusAnswered  = "answered"
	decisionStatusConsumed  = "consumed"
)

// Request records one scoped decision, approval or person-only action.
// Scope binds reusable evidence to the subject, revision and relevant policy.
type Request struct {
	ID, Policy, Mode, Subject, Revision string
	PolicyVersion, Scope                string
	Evidence, Consequence               string
	Status, Answer, Receipt             string
	CreatedBy, AnsweredBy, ConsumedBy   string
	Performer, Reviewer                 string
	Effect                              string
	Options                             []string
}

func validatePolicies(cfg Config) error {
	fields := map[string]string{}
	for name, policy := range cfg.Policies {
		if strings.TrimSpace(name) == "" {
			return errors.New("policy name is required")
		}
		mode := normalizePolicyMode(policy.Mode)
		if policy.Field != "" {
			if prior := fields[policy.Field]; prior != "" {
				return fmt.Errorf("policies %q and %q conflict on intake field %q", prior, name, policy.Field)
			}
			fields[policy.Field] = name
			if strings.TrimSpace(policy.Value) == "" || mode == "decision" || policy.PerformerRole == "" {
				return fmt.Errorf("policy %q needs a fixed correction and performer", name)
			}
		}
		switch mode {
		case "delegated":
			if policy.Field == "" {
				return fmt.Errorf("policy %q: delegated remedy must name a missing intake field", name)
			}
			if policy.PerformerRole == "" {
				return fmt.Errorf("policy %q: delegated execution requires a performer role", name)
			}
		case "decision":
			if policy.ReviewerRole == "" {
				return fmt.Errorf("policy %q: decision requires a reviewer role", name)
			}
		case "approval":
			if policy.ReviewerRole == "" {
				return fmt.Errorf("policy %q: approval requires a reviewer role", name)
			}
		case "person":
			if policy.PerformerRole == "" {
				return fmt.Errorf("policy %q: person-only action requires a performer role", name)
			}
		default:
			return fmt.Errorf("policy %q: unsupported mode %q", name, policy.Mode)
		}
		if policy.Version == "" {
			return fmt.Errorf("policy %q: version is required for scoped evidence reuse", name)
		}
	}
	return nil
}

func (f *Factory) decision(s *State, actor string, c Command) (Result, error) {
	if s == nil {
		return Result{}, errors.New("decision requires state")
	}
	if err := validatePolicies(s.Config); err != nil {
		return Result{}, err
	}
	switch c.Op {
	case "resolve":
		return resolveDecision(s, actor, c)
	case "answer":
		return answerDecision(s, actor, c)
	case "consume":
		return consumeDecision(s, actor, c)
	default:
		return Result{}, fmt.Errorf("unsupported decision operation %q", c.Op)
	}
}

func resolveDecision(s *State, actor string, c Command) (Result, error) {
	policyName, policy, err := decisionPolicy(s, c)
	if err != nil {
		return Result{}, err
	}
	subject, revision := decisionSubject(c)
	if subject == "" {
		return Result{}, errors.New("decision subject is required")
	}
	scope := decisionScope(policyName, policy, subject, revision)
	if existing := s.Requests[requestID(scope)]; existing != nil {
		if existing.Scope != scope {
			return Result{}, errors.New("request scope conflict")
		}
		if existing.Mode == "decision" && len(c.Options) > 0 && !slices.Equal(existing.Options, c.Options) {
			return Result{}, errors.New("changed options require a new revision")
		}
		if existing.Mode == "approval" && policy.Field != "" && existing.Effect == "" && approvedAnswer(existing.Answer) {
			if actor != existing.CreatedBy {
				return Result{}, errors.New("only the original performer may apply the approved remedy")
			}
			if err := applyRemedy(s, actor, existing, policy); err != nil {
				return Result{}, err
			}
		}
		return Result{ID: existing.ID, Request: existing, Message: existing.Status}, nil
	}

	mode := normalizePolicyMode(policy.Mode)
	if policy.Field != "" {
		if _, err := remedyItem(s, subject, policy); err != nil {
			return Result{}, err
		}
		if err := kernel.Require(s.Authority, actor, s.Config.Flow.Stations[s.Config.Flow.Start].Role); err != nil {
			return Result{}, err
		}
	}
	if mode != "person" && policy.PerformerRole != "" {
		if err := kernel.Require(s.Authority, actor, policy.PerformerRole); err != nil {
			return Result{}, err
		}
	}
	req := &Request{
		ID:            requestID(scope),
		Policy:        policyName,
		Mode:          mode,
		Subject:       subject,
		Revision:      revision,
		PolicyVersion: policy.Version,
		Scope:         scope,
		Evidence:      c.Evidence,
		Consequence:   c.Fields["consequence"],
		Status:        decisionStatusOpen,
		CreatedBy:     actor,
		Performer:     policy.PerformerRole,
		Reviewer:      policy.ReviewerRole,
		Options:       slices.Clone(c.Options),
	}
	if req.Consequence == "" {
		req.Consequence = c.Fields["effect"]
	}
	switch mode {
	case "delegated":
		if err := kernel.Require(s.Authority, actor, policy.PerformerRole); err != nil {
			return Result{}, err
		}
		req.Status = decisionStatusDelegated
		req.Answer = "delegated"
		req.AnsweredBy = actor
		if err := applyRemedy(s, actor, req, policy); err != nil {
			return Result{}, err
		}
	case "decision":
		unique := map[string]bool{}
		for _, option := range req.Options {
			option = strings.TrimSpace(option)
			if option == "" || unique[option] {
				return Result{}, errors.New("decision options must be distinct and nonblank")
			}
			unique[option] = true
		}
		if len(req.Options) < 2 || req.Consequence == "" || strings.TrimSpace(req.Evidence) == "" {
			return Result{}, errors.New("decision requires options and consequence")
		}
	case "approval", "person":
		// Opening the request is the interruption. Replays reuse it by scope.
	default:
		return Result{}, fmt.Errorf("unsupported decision mode %q", policy.Mode)
	}
	rememberRequest(s, req)
	recordDecision(s, actor, c.Op, req)
	return Result{ID: req.ID, Request: req, Message: req.Status}, nil
}

func answerDecision(s *State, actor string, c Command) (Result, error) {
	req, policy, err := answeredRequest(s, c)
	if err != nil {
		return Result{}, err
	}
	if err := requireScope(req, policy, c); err != nil {
		return Result{}, err
	}
	if req.Status == decisionStatusAnswered || req.Status == decisionStatusConsumed {
		if req.AnsweredBy != actor || req.Receipt != c.Receipt || req.Answer != c.Answer {
			return Result{}, fmt.Errorf("request %q already has a different answer", req.ID)
		}
		return Result{ID: req.ID, Request: req, Message: req.Status}, nil
	}

	switch req.Mode {
	case "decision":
		if err := kernel.Require(s.Authority, actor, policy.ReviewerRole); err != nil {
			return Result{}, err
		}
		if len(req.Options) == 0 || req.Consequence == "" {
			return Result{}, errors.New("decision answer requires recorded options and consequence")
		}
		if c.Answer == "" || !slices.Contains(req.Options, c.Answer) {
			return Result{}, errors.New("decision answer must select one recorded option")
		}
		req.Answer = c.Answer
	case "approval":
		if err := kernel.Require(s.Authority, actor, policy.ReviewerRole); err != nil {
			return Result{}, err
		}
		if actor == req.CreatedBy || actor == c.Fields["performer"] {
			return Result{}, errors.New("performer cannot certify its own approval")
		}
		if c.Answer != "approved" && c.Answer != "rejected" {
			return Result{}, errors.New("an explicit approved or rejected answer is required")
		}
		req.Answer = c.Answer
	case "person":
		if err := requirePersonRole(s.Authority, actor, policy.PerformerRole); err != nil {
			return Result{}, err
		}
		if c.Answer != "performed" {
			return Result{}, errors.New("a personal action cannot be replaced by approval")
		}
		req.Answer = c.Answer
		if c.Receipt != receiptFor(req, actor, req.Answer) {
			return Result{}, errors.New("person-only action requires a verified receipt")
		}
		req.Receipt = c.Receipt
		if policy.Field != "" {
			if err := applyRemedy(s, actor, req, policy); err != nil {
				return Result{}, err
			}
		}
	default:
		return Result{}, fmt.Errorf("request %q is %s, not answerable", req.ID, req.Mode)
	}

	req.Status = decisionStatusAnswered
	req.AnsweredBy = actor
	recordDecision(s, actor, c.Op, req)
	return Result{ID: req.ID, Request: req, Message: req.Status}, nil
}

func consumeDecision(s *State, actor string, c Command) (Result, error) {
	req, policy, err := answeredRequest(s, c)
	if err != nil {
		return Result{}, err
	}
	if err := requireScope(req, policy, c); err != nil {
		return Result{}, err
	}
	if policy.ReviewerRole != "" {
		if err := kernel.Require(s.Authority, actor, policy.ReviewerRole); err != nil {
			return Result{}, err
		}
	}
	switch req.Status {
	case decisionStatusAnswered, decisionStatusConsumed, decisionStatusDelegated:
	default:
		return Result{}, fmt.Errorf("request %q has no consumable answer", req.ID)
	}
	if req.Mode == "approval" && !approvedAnswer(req.Answer) {
		return Result{}, fmt.Errorf("request %q was not approved", req.ID)
	}
	if req.Status != decisionStatusConsumed {
		req.Status = decisionStatusConsumed
		req.ConsumedBy = actor
		recordDecision(s, actor, c.Op, req)
	}
	return Result{ID: req.ID, Request: req, Message: req.Status}, nil
}

func decisionPolicy(s *State, c Command) (string, Policy, error) {
	name := c.Policy
	if name == "" {
		name = c.Fields["policy"]
	}
	if name == "" {
		return "", Policy{}, errors.New("policy is required")
	}
	policy, ok := s.Config.Policies[name]
	if !ok {
		return "", Policy{}, fmt.Errorf("unknown policy %q", name)
	}
	return name, policy, nil
}

func answeredRequest(s *State, c Command) (*Request, Policy, error) {
	policyName, policy, err := decisionPolicy(s, c)
	if err != nil {
		return nil, Policy{}, err
	}
	subject, revision := decisionSubject(c)
	scope := ""
	if subject != "" {
		scope = decisionScope(policyName, policy, subject, revision)
	}
	req := findRequest(s, c.ID, scope)
	if req == nil {
		return nil, Policy{}, errors.New("no reusable request for scope")
	}
	if req.Policy != policyName {
		return nil, Policy{}, fmt.Errorf("request %q belongs to policy %q", req.ID, req.Policy)
	}
	return req, policy, nil
}

func requireScope(req *Request, policy Policy, c Command) error {
	subject := c.Fields["subject"]
	if subject == "" && c.ID != req.ID {
		subject = c.ID
	}
	revision := firstNonEmpty(c.Fields["revision"], c.Revision)
	scope := decisionScope(req.Policy, policy, firstNonEmpty(subject, req.Subject), firstNonEmpty(revision, req.Revision))
	if scope != req.Scope {
		return errors.New("decision evidence is not valid for this subject, revision or policy")
	}
	return nil
}

func decisionSubject(c Command) (string, string) {
	subject := firstNonEmpty(c.Fields["subject"], c.ID)
	revision := firstNonEmpty(c.Fields["revision"], c.Revision)
	return subject, revision
}

// A policy can supply one missing value, never overwrite a submitted value,
// edit the workflow, or clear an unrelated hold.
func remedyItem(s *State, subject string, policy Policy) (*Item, error) {
	it := s.Items[subject]
	if it == nil || it.Cancelled || it.Station != s.Config.Flow.Start || it.Hold == nil || it.Hold.Obligation != "fields" || strings.TrimSpace(it.Fields[policy.Field]) != "" {
		return nil, errors.New("remedy requires a held intake with the declared field missing")
	}
	if err := storyReady(s, it); err != nil {
		return nil, err
	}
	return it, nil
}

func applyRemedy(s *State, actor string, req *Request, policy Policy) error {
	if err := kernel.Require(s.Authority, actor, policy.PerformerRole); err != nil {
		return err
	}
	it, err := remedyItem(s, req.Subject, policy)
	if err != nil {
		return err
	}
	// resolve is the intake worker's conditional request to advance once
	// this exact correction is made. A personal receipt fulfils only the
	// correction, never the worker's authority at the intake gate.
	if err := kernel.Require(s.Authority, req.CreatedBy, s.Config.Flow.Stations[it.Station].Role); err != nil {
		return err
	}
	it.Fields = mergeStoryFields(it.Fields, map[string]string{policy.Field: policy.Value})
	if err := kernel.CheckFields(s.Config.Flow.Stations[it.Station].Checks, it.Fields); err != nil {
		return err
	}
	it.WorkflowScope = storyScope(s, it)
	req.Effect = digest(it.Fields)
	s.record(actor, "remedy", it.ID, it.Station, req.Scope)
	_, err = passStoryStation(s, req.CreatedBy, it, req.Effect)
	return err
}

func normalizePolicyMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "delegate", "delegated", "delegated execution":
		return "delegated"
	case "decision", "decide":
		return "decision"
	case "approval", "approve", "approval required":
		return "approval"
	case "person", "person-only", "person only", "action", "person-only action":
		return "person"
	default:
		return strings.ToLower(strings.TrimSpace(mode))
	}
}

func rememberRequest(s *State, req *Request) {
	if s.Requests == nil {
		s.Requests = map[string]*Request{}
	}
	s.Requests[req.ID] = req
}

func findRequest(s *State, id, scope string) *Request {
	if s == nil || s.Requests == nil {
		return nil
	}
	if id != "" {
		if req := s.Requests[id]; req != nil {
			return req
		}
	}
	for _, req := range s.Requests {
		if req.Scope == scope {
			return req
		}
	}
	return nil
}

func requestID(scope string) string {
	return "req-" + scope[:16]
}

func decisionScope(policyName string, policy Policy, subject, revision string) string {
	return digest(struct {
		Name              string
		Policy            Policy
		Subject, Revision string
	}{policyName, policy, subject, revision})
}

func requirePersonRole(auth kernel.Authority, actor, role string) error {
	if err := kernel.Require(auth, actor, role); err != nil {
		return err
	}
	principal, ok := auth[actor]
	if !ok {
		return fmt.Errorf("unknown actor %q", actor)
	}
	if !principal.Person {
		return fmt.Errorf("actor %q is not a person", actor)
	}
	return nil
}

func receiptFor(req *Request, actor, answer string) string {
	return "receipt:" + digest(struct{ Scope, Actor, Answer string }{req.Scope, actor, answer})
}

func approvedAnswer(answer string) bool { return answer == "approved" }

func recordDecision(s *State, actor, operation string, req *Request) {
	s.record(actor, operation, req.ID, "decision", req.Scope)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
