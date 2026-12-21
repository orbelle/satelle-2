package judge

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
)

func (x *suite) wait(r *factory.CheckResult, cause string, reason error) error {
	r.Result, r.Cause, r.Exit = "wait", cause, -1
	var err error
	r.Output, err = x.f.PutBlob([]byte(reason.Error()))
	return err
}

// noteReset records the reset an unavailable reviewer waits on; a
// sibling gate running concurrently reads it (resetOf).
func (x *suite) noteReset(a factory.ReviewAttempt) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if reset, err := time.Parse(time.RFC3339, a.Reset); err == nil && reset.After(x.reset[a.Agent]) {
		if x.reset == nil {
			x.reset = map[string]time.Time{}
		}
		x.reset[a.Agent] = reset
	}
}

// resetOf is the reset agent waits on (zero: none known).
func (x *suite) resetOf(agent string) time.Time {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.reset[agent]
}

// Reuse a valid verdict when a sibling or another panel seat waited. A
// retry is not another opportunity to choose a more favourable verdict.
func (x *suite) history(r *factory.CheckResult) (previous factory.CheckResult, votes map[string]factory.ReviewAttempt) {
	votes = map[string]factory.ReviewAttempt{}
	for _, e := range x.state.ItemEvents(x.item.ID) {
		if e.Operation == factory.OpResume && e.Subject == x.item.ID {
			votes = map[string]factory.ReviewAttempt{}
			if resumeResets(e, x.item.Station) {
				previous = factory.CheckResult{}
			}
			continue
		}
		if e.Subject != x.item.ID || e.Station != x.item.Station || e.Operation != factory.OpGateResult {
			continue
		}
		var past factory.CheckResult
		if json.Unmarshal([]byte(e.Evidence), &past) != nil || past.Gate != r.Gate {
			continue
		}
		if past.Round == r.Round-1 {
			previous = past
		}
		if past.Presented == r.Presented && past.Round == r.Round && past.GateDigest == r.GateDigest {
			for _, a := range past.Reviews {
				if a.Result == "pass" || a.Result == "reject" {
					a.Reused = true
					votes[a.Agent] = a
				}
			}
		}
	}
	return previous, votes
}

func resumeResets(e factory.Event, station string) bool {
	var ev struct{ Station, To string }
	if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
		return true
	}
	return station == e.Station || station == ev.Station || station == ev.To
}

// The frozen Markdown preserves section headings, their order and any
// preamble. For field-only items render every section deterministically.
// Never derive AC addresses from a working file or the current shape.
func writeStory(b *strings.Builder, item *factory.Item) {
	if item.Category != "" {
		fmt.Fprintf(b, "Category: %s\n", item.Category)
	}
	if len(item.Tags) > 0 {
		fmt.Fprintf(b, "Tags: %s\n", strings.Join(item.Tags, ", "))
	}
	b.WriteString("Story sections:\n")
	if body := item.Fields["body"]; body != "" {
		fmt.Fprintln(b, body)
	} else {
		for _, key := range slices.Sorted(maps.Keys(item.Fields)) {
			if !slices.Contains(kernel.ReservedFields, key) {
				fmt.Fprintf(b, "## %s\n%s\n", key, item.Fields[key])
			}
		}
	}
	if len(item.Criteria) > 0 {
		b.WriteString("Frozen criteria (cite these IDs):\n")
		for _, c := range item.Criteria {
			fmt.Fprintf(b, "%s: %s\n", c.ID, c.Text)
		}
	}
}

func (x *suite) inputs(ctx context.Context, repo string, r *review, previous factory.CheckResult, checks []factory.CheckResult) (string, error) {
	item, result := x.item, r.result
	var b strings.Builder
	var parts kernel.Start
	from := 0
	begin := func() { from = b.Len() }
	end := func(part string) { parts.Add(part, b.Len()-from) }
	fmt.Fprintf(&b, "Story %s in %s: %s\nWorkflow %s station %s gate %s (%s) round %d\nPolicy %s\n",
		item.ID, item.Member, item.Fields["title"], item.Workflow, item.Station, result.Gate, result.Kind, result.Round, result.Policy)
	begin()
	if c := x.p.ConstitutionPrompt(item.Member); c != "" {
		fmt.Fprintf(&b, "Constitution in force (applied policy %s; a change to it in the diff is not in force):\n", x.p.Revision)
		b.WriteString(c)
	}
	end(kernel.PartConstitution)
	begin()
	b.WriteString(kernel.KernelPrinciplesPrompt())
	end(kernel.PartPrinciples)
	if result.Kind == "approval" && len(x.weakening) > 0 {
		// The approver sees why it is one of two (SPEC 13).
		b.WriteString("The weakening check reported gates this revision removes, weakens or demotes, or constitution files it changes. This approval needs a second, " +
			"independent reviewer. The weakening findings:\n")
		for _, f := range x.weakening {
			fmt.Fprintf(&b, "- %s %s: %s\n", f.ID, f.Location, f.Text)
		}
	}
	begin()
	fmt.Fprintf(&b, "Review skill %s:\n%s\n", r.skillName, r.skill)
	end(kernel.PartSkill)
	begin()
	writeStory(&b, item)
	writeAnswers(&b, x.state.Answers(item.ID))
	end(kernel.PartStory)
	begin()
	writeRecords(&b, x.records)
	end(kernel.PartRecords)
	for _, c := range checks {
		fmt.Fprintf(&b, "Check %s: %s (output %s)\n", c.Gate, c.Result, c.Output)
		if out, err := x.f.Blob(c.Output); err == nil && len(out) > 0 && x.p.Gates[c.Gate].Report == kernel.ReportWhole {
			fmt.Fprintf(&b, "Whole report of %s:\n%s\n", c.Gate, out)
		} else if err == nil && len(out) > 0 {
			const tail = 4096
			if len(out) > tail {
				out = append([]byte("…\n"), out[len(out)-tail:]...)
			}
			fmt.Fprintf(&b, "Output of %s (its last %d bytes at most):\n%s\n", c.Gate, tail, out)
		}
	}
	if result.Revision == "" {
		begin()
		fmt.Fprintf(&b, "Presented records and no revision: the station read %s at %s and changed no file, so there is no diff; review the records above.\n", item.Member, result.Base)
		end(kernel.PartDiff)
		if result.Round > 1 && previous.Round == result.Round-1 {
			earlier, _ := json.Marshal(previous.Findings)
			begin()
			fmt.Fprintf(&b, "Earlier findings: %s\n", earlier)
			end(kernel.PartFindings)
		}
		if result.Round > 1 && previous.Round != result.Round-1 {
			fmt.Fprintf(&b, "No earlier review of round %d is on record: the records above are unreviewed.\n", result.Round-1)
		}
		r.parts = parts
		return b.String(), nil
	}
	res, resolving, err := x.resolution(ctx, repo, r)
	if err != nil {
		return "", err
	}
	if resolving {
		begin()
		res.write(&b, result.Revision)
		end(kernel.PartDiff)
		r.resolves, r.result.Resolves = &res, res.pass.Revision
		r.parts = parts
		return b.String(), nil
	}
	diff, err := gate.Diff(ctx, repo, result.Base, result.Revision)
	if err != nil {
		return "", err
	}
	begin()
	fmt.Fprintf(&b, "Diff %s..%s:\n%s\n", result.Base, result.Revision, diff)
	end(kernel.PartDiff)
	if result.Round > 1 && previous.Revision == "" {
		fmt.Fprintf(&b, "No earlier review of round %d is on record: the whole diff above is unreviewed.\n", result.Round-1)
	}
	if result.Round > 1 && previous.Revision != "" {
		rework, err := gate.Diff(ctx, repo, previous.Revision, result.Revision)
		if err != nil {
			return "", err
		}
		earlier, _ := json.Marshal(previous.Findings)
		begin()
		fmt.Fprintf(&b, "Earlier findings: %s\n", earlier)
		end(kernel.PartFindings)
		begin()
		fmt.Fprintf(&b, "Rework diff %s..%s:\n%s\n", previous.Revision, result.Revision, rework)
		end(kernel.PartDiff)
	}
	r.parts = parts
	return b.String(), nil
}

func (x *suite) panel(ctx context.Context, review *review, checks []factory.CheckResult) error {
	r := &review.result
	// Reject legacy declarations before reusing votes or starting any
	// session, including when the driver supplies its own launcher.
	for _, agent := range review.roster {
		if kernel.DeclaresVerdictFile(x.p.Agents[agent].Launch) {
			return x.wait(r, "launch", fmt.Errorf("agent %q: %w", agent, errVerdictFile))
		}
	}
	previous, votes := x.history(r)
	repo, err := gate.Checkout(x.control, x.item.Member)
	if err != nil {
		return x.wait(r, "launch", err)
	}
	writer, scope := gate.WriterScope(x.p.Workflows[x.item.Workflow], x.item.Station)
	candidate := gate.ReviewCandidate{Repo: repo, Base: r.Base, Revision: gate.Tree(*r), Writer: writer, Scope: scope}
	if err := gate.VerifyReviewWiring(ctx, x.control, r.Policy, candidate); err != nil {
		return x.wait(r, "launch", err)
	}
	review.checks = checks
	input, err := x.inputs(ctx, repo, review, previous, checks)
	if err != nil {
		return x.wait(r, "launch", err)
	}
	var earliest time.Time
	var unavailable *factory.ReviewAttempt
	need := max(1, review.def.Panel)
	// A previously unavailable higher-ranked agent cannot replace a vote.
	agents := slices.Clone(review.roster)
	slices.SortStableFunc(agents, func(a, b string) int {
		_, votedA := votes[a]
		_, votedB := votes[b]
		if votedA == votedB {
			return 0
		}
		if votedA {
			return -1
		}
		return 1
	})
	// cooling reports whether agent waits on a reset, noting it.
	cooling := func(agent string) bool {
		until := x.resetOf(agent)
		if !until.After(time.Now()) {
			return false
		}
		if r.Excluded == nil {
			r.Excluded = map[string]string{}
		}
		r.Excluded[agent] = "reset " + until.UTC().Format(time.RFC3339)
		if earliest.IsZero() || until.Before(earliest) {
			earliest = until
		}
		return true
	}
	// seated marks the roster entries whose seat a vote filled: a backup
	// judges only in place of an entry that gave none (SPEC 22.3 decision
	// 3), and its entry is not asked after it.
	seated := map[string]bool{}
	seat := func(agent string) string { return cmp.Or(review.backupOf[agent], agent) }
	for _, agent := range agents {
		if seated[seat(agent)] {
			continue
		}
		vote, ok := votes[agent]
		if !ok {
			over, err := x.overLimit(agent, input, review)
			if err != nil {
				return err
			}
			if over != nil {
				r.Reviews = append(r.Reviews, *over)
				unavailable = over
				continue
			}
			if cooling(agent) {
				continue
			}
			// Wait for a place under max_reviewers and the agent's
			// max_parallel, then look again: a sibling gate's session may
			// have met the agent's quota meanwhile.
			if err := review.turn(ctx); err != nil {
				return x.wait(r, "launch", fmt.Errorf("waiting for the previous gate: %w", err))
			}
			release, err := x.acquire(ctx, agent)
			if err != nil {
				return x.wait(r, "launch", fmt.Errorf("waiting for a reviewer session: %w", err))
			}
			if cooling(agent) {
				release()
				continue
			}
			review.begun()
			for attempt := 0; attempt < 2; attempt++ {
				vote, err = x.attempt(ctx, repo, agent, input, review, attempt)
				if err != nil {
					release()
					return err
				}
				r.Reviews = append(r.Reviews, vote)
				if vote.Result == "wait" {
					// Note a quota or cooldown reset before release, so a
					// sibling gate waiting in acquire sees it when it wakes.
					x.noteReset(vote)
				}
				if vote.Cause != "verdict" || vote.Tampered {
					break
				}
			}
			release()
		} else {
			r.Reviews = append(r.Reviews, vote)
		}
		r.Output, r.Exit, r.Cause = vote.Output, vote.Exit, vote.Cause
		r.Command = strings.Join(x.p.Agents[agent].Launch, " ")
		if vote.Result == "wait" {
			unavailable = &vote
			x.noteReset(vote)
			if until := x.resetOf(agent); until.After(time.Now()) && (earliest.IsZero() || until.Before(earliest)) {
				earliest = until
			}
			if vote.Cause == "verdict" || ctx.Err() != nil {
				break
			}
			continue
		}
		seated[seat(agent)] = true
		blocking, deferred := scopeFindings(r.Round, vote.Findings)
		if review.resolves != nil {
			blocking, deferred = review.resolves.confine(blocking, deferred)
		}
		r.Findings = append(r.Findings, blocking...)
		r.Deferred = append(r.Deferred, deferred...)
		need--
		if need == 0 {
			r.Result = "pass"
			if len(r.Findings) > 0 {
				r.Result = "reject"
			}
			return nil
		}
	}
	r.Result = "wait"
	if !earliest.IsZero() {
		r.Reset = earliest.UTC().Format(time.RFC3339)
	}
	if unavailable == nil {
		return x.wait(r, "quota", fmt.Errorf("waiting for roster %q", review.def.Roster))
	}
	r.Output, r.Exit, r.Cause = unavailable.Output, unavailable.Exit, unavailable.Cause
	r.Command = strings.Join(x.p.Agents[unavailable.Agent].Launch, " ")
	if r.Cause == factory.CauseSize {
		r.Cause = CauseExec
	}
	if r.Cause == CauseExec && !execOnly(r.Reviews, earliest) {
		r.Cause = "launch" // another entry may yet run: a wait, not a hold
	}
	return nil
}

// execOnly reports whether every reviewer this run tried failed to exec
// permanently and none waits for a reset: only then is the gate's wait
// one that retrying will not end.
func execOnly(reviews []factory.ReviewAttempt, earliest time.Time) bool {
	if !earliest.IsZero() {
		return false
	}
	for _, a := range reviews {
		if a.Result == "wait" && !a.Reused && a.Cause != CauseExec && a.Cause != factory.CauseSize {
			return false
		}
	}
	return true
}

// acquire takes a reviewer session's place under [driver] max_reviewers
// and the agent's max_parallel (no bound without Sessions) and returns its
// release.
func (x *suite) acquire(ctx context.Context, agent string) (func(), error) {
	if x.Sessions == nil {
		return func() {}, nil
	}
	return x.Sessions.Acquire(ctx, agent, x.p.Driver.ReviewLimit(), x.p.Agents[agent].MaxParallel)
}

// verdictContract restates, in a pointer prompt, the output the full
// review prompt defines.
const verdictContract = "Print only the verdict in the format that file defines: exactly APPROVED alone, or CHANGES_REQUESTED " +
	"followed by one line per finding (ID FILE:LINE AC1,AC2 SCOPE TEXT). Print nothing else, no Markdown or commentary, and write no verdict file."

func (x *suite) prompt(session, agent, input string, r *review, retry int) (prompt, contextText string, start kernel.Start) {
	a := x.p.Agents[agent]
	contextText = fmt.Sprintf("Session %s agent %s family %s launcher %q\n%s", session, agent, a.Family, a.Launch, input)
	prompt = instructions + approvalRiskInstructions(r.risk)
	if r.def.Kind == "approval" {
		prompt += approvalInstructions
	}
	prompt += "Return the verdict on stdout only. Do not write any verdict file.\n"
	if retry > 0 {
		prompt += "The previous reply was malformed. Follow the exact verdict format.\n"
	}
	prompt += contextText
	start = kernel.Start{Parts: slices.Clone(r.parts.Parts)}
	start.Finish(len(prompt))
	return prompt, contextText, start
}

func (x *suite) overLimit(agent, input string, r *review) (*factory.ReviewAttempt, error) {
	a := x.p.Agents[agent]
	session := x.item.ID + "-" + rand.Text()
	prompt, contextText, start := x.prompt(session, agent, input, r, 0)
	reason := a.OverPrompt(start.Total)
	if reason == "" {
		return nil, nil
	}
	v := factory.ReviewAttempt{Agent: agent, Family: a.Family, Session: session, Result: "wait", Exit: -1, Cause: factory.CauseSize, Start: &start}
	if of := r.backupOf[agent]; of != "" {
		v.Fallback, v.InsteadOf = true, of
	}
	var err error
	if v.Prompt, err = x.f.PutBlob([]byte(prompt)); err != nil {
		return nil, err
	}
	if v.Context, err = x.f.PutBlob([]byte(contextText)); err != nil {
		return nil, err
	}
	if v.Output, err = x.f.PutBlob([]byte(start.Refusal(reason) + "; not launched, and never cut to fit")); err != nil {
		return nil, err
	}
	return &v, nil
}

func (x *suite) attempt(parent context.Context, repo, agent, input string, r *review, retry int) (factory.ReviewAttempt, error) {
	a := x.p.Agents[agent]
	v := factory.ReviewAttempt{Agent: agent, Family: a.Family, Session: x.item.ID + "-" + rand.Text(), Result: "wait", Exit: -1,
		Unavailable: a.Unavailable}
	if of := r.backupOf[agent]; of != "" {
		v.Fallback, v.InsteadOf = true, of
	}
	ctx, cancel := context.WithTimeout(parent, r.timeout)
	defer cancel()
	prompt, contextText, start := x.prompt(v.Session, agent, input, r, retry)
	v.Start = &start
	var err error
	if v.Prompt, err = x.f.PutBlob([]byte(prompt)); err != nil {
		return v, err
	}
	if v.Context, err = x.f.PutBlob([]byte(contextText)); err != nil {
		return v, err
	}
	var raw []byte
	err = gate.Detached(ctx, repo, gate.Tree(r.result), func(dir string) error {
		defer permissions(dir, true)
		if err := permissions(dir, false); err != nil {
			return err
		}
		// A prompt file goes beside the read-only checkout, in the private
		// directory gate.Detached removes, never into the reviewed tree.
		s := Session{Name: v.Session, Agent: agent, Dir: dir, Launch: slices.Clone(a.Launch), Prompt: prompt,
			PromptDir: filepath.Dir(dir), Contract: approvalContract(r.def.Kind, r.risk), MaxArgBytes: a.ArgLimit().Bytes}
		if a.Harness == "claude" {
			settings, err := hook.ReviewSettings(x.p, x.p.Members["self"].Origin)
			if err != nil {
				return err
			}
			if err := s.claudeSettings(settings); err != nil {
				return err
			}
		}
		d := s.Measure(ctx)
		start.Exec, start.Delivery = d.Exec, d.Note
		if d.Refused != "" {
			return refusedStart{start.Refusal(fmt.Sprintf("start %d bytes: %s", start.Total, d.Refused))}
		}
		var launchErr error
		raw, v.Exit, launchErr = x.launch(ctx, s)
		if launchErr != nil {
			return launchErr
		}
		return gate.VerifyReadOnly(ctx, dir, gate.Tree(r.result))
	})
	var refused refusedStart
	switch {
	case errors.As(err, &refused):
		v.Cause, raw, err = factory.CauseSize, []byte(refused.Error()+"; not launched, and never cut to fit"), nil
	case errors.Is(err, errUndeclaredVerdict):
		v.Cause, v.Tampered = "verdict", true
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		v.Cause = "timeout"
	case v.Exit == 75:
		v.Cause, v.Reset = quota(raw)
	case PermanentLaunch(err):
		v.Cause = CauseExec
	case err != nil || v.Exit != 0 || ctx.Err() != nil:
		// A failed reviewer that said why (the SATELLE-WAIT first line, or
		// output matching the agent's [agents.X.unavailable] patterns) is
		// unavailable for that cause (SPEC 22.3 decision 2); otherwise its
		// launch failed.
		v.Cause = "launch"
		if cause, reset, ok := kernel.WaitLine(raw); ok {
			v.Cause, v.Reset = cause, reset
		} else if cause := a.Unavailable.Match(string(raw)); cause != "" {
			v.Cause = cause
		}
	default:
		body, risk := raw, (*factory.RiskVerdict)(nil)
		if r.def.Kind == "approval" {
			body, risk = splitApprovalRisk(raw, r.risk)
		}
		var findings []factory.Finding
		var evidence []factory.CriterionEvidence
		var parseErr error
		if r.def.Kind == "approval" {
			findings, evidence, parseErr = parseApproval(body, r.rubric, x.item, x.evidence(repo, r))
		} else {
			findings, parseErr = parseVerdict(body, r.rubric)
		}
		if parseErr != nil || !validCitations(x.item, findings) {
			v.Cause = "verdict"
		} else {
			v.Result, v.Findings, v.Risk, v.Evidence = "pass", findings, risk, evidence
			if len(findings) > 0 {
				v.Result = "reject"
			}
		}
	}
	if len(raw) == 0 && err != nil {
		raw = []byte(err.Error())
	}
	v.Output, err = x.f.PutBlob(raw)
	return v, err
}

type refusedStart struct{ reason string }

func (r refusedStart) Error() string { return r.reason }

// quota reads an exit 75's cause and reset: its SATELLE-WAIT first line,
// else quota with no reset.
func quota(raw []byte) (cause, reset string) {
	if cause, reset, ok := kernel.WaitLine(raw); ok {
		return cause, reset
	}
	return kernel.CauseQuota, ""
}

func (x *suite) evidence(repo string, r *review) evidenceCheck {
	var changed map[string]bool
	return func(ref string) error {
		kind, name, _ := strings.Cut(ref, ":")
		switch kind {
		case "gate":
			if x.gateResultOn(name, r) {
				return nil
			}
			return fmt.Errorf("no result of gate %q on revision %.12s", name, r.result.Revision)
		case "test":
			if name == "" {
				return errors.New("no test named")
			}
			if out, err := gitx.Run(repo, "grep", "-l", "-w", "-F", "-e", name, gate.Tree(r.result), "--"); err != nil || out == "" {
				return fmt.Errorf("no test %q in revision %.12s", name, r.result.Revision)
			}
			return nil
		}
		file, line, ok := splitLocation(ref)
		if !ok || path.IsAbs(file) || path.Clean(file) != file || strings.HasPrefix(file, "../") {
			return errors.New("evidence is gate:NAME, test:NAME or FILE:LINE")
		}
		if r.result.Revision == "" {
			body, err := gitx.Raw(repo, nil, "show", r.result.Base+":"+file)
			if err != nil || lineCount(body) < line {
				return fmt.Errorf("%s has no line %d at %.12s", file, line, r.result.Base)
			}
			return nil
		}
		if changed == nil {
			changed = map[string]bool{}
			out, err := gitx.Run(repo, "diff", "--name-only", "--no-renames", r.result.Base, r.result.Revision, "--")
			if err != nil {
				return err
			}
			for f := range strings.SplitSeq(out, "\n") {
				changed[f] = true
			}
		}
		if !changed[file] {
			return fmt.Errorf("%s is not changed within %.12s..%.12s", file, r.result.Base, r.result.Revision)
		}
		body, err := gitx.Raw(repo, nil, "show", r.result.Revision+":"+file)
		if err != nil || lineCount(body) < line {
			return fmt.Errorf("%s has no line %d at %.12s", file, line, r.result.Revision)
		}
		return nil
	}
}

func lineCount(body []byte) int {
	n := bytes.Count(body, []byte("\n"))
	if len(body) > 0 && body[len(body)-1] != '\n' {
		n++
	}
	return n
}

func (x *suite) gateResultOn(name string, r *review) bool {
	if name == r.result.Gate {
		return false
	}
	cites := func(c factory.CheckResult) bool {
		return c.Gate == name && c.Revision == r.result.Revision && c.Result != "wait"
	}
	for _, c := range r.checks {
		if cites(c) {
			return true
		}
	}
	for _, e := range x.state.ItemEvents(x.item.ID) {
		if e.Operation != factory.OpGateResult {
			continue
		}
		var past factory.CheckResult
		if json.Unmarshal([]byte(e.Evidence), &past) == nil && cites(past) {
			return true
		}
	}
	return false
}

func writeAnswers(b *strings.Builder, answers []factory.Answer) {
	if len(answers) == 0 {
		return
	}
	b.WriteString("Answers recorded on the story, each given with satelle resume --why to the hold it names (oldest first, newest last):\n")
	for _, a := range answers {
		fmt.Fprintf(b, "- %s\n", a.Line())
	}
}

func writeRecords(b *strings.Builder, records []factory.RecordBody) {
	for _, r := range records {
		fmt.Fprintf(b, "Record %s (sha256 %s, station %s, round %d):\n%s\n", r.Name, r.SHA256, r.Station, r.Round, strings.TrimRight(string(r.Body), "\n"))
	}
}
