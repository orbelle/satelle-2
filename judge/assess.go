package judge

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

type AssessResult struct {
	Assessment factory.Assessment
	Attempts   []factory.ReviewAttempt
}

func (runner Runner) Assess(ctx context.Context, f Ledger, control, id string) (AssessResult, error) {
	if runner.Launcher == nil {
		runner.Launcher = Headless{}
	}
	if runner.Sessions == nil {
		runner.Sessions = &Sessions{}
	}
	s, err := f.Snapshot()
	if err != nil {
		return AssessResult{}, err
	}
	it := s.Items[id]
	if it == nil || !it.AwaitsAssessment() || s.Policy == nil {
		return AssessResult{}, fmt.Errorf("%s does not wait in the inbox for a risk assessment", id)
	}
	p, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return AssessResult{}, err
	}
	pending := *it.Assessing
	flow := p.Workflows[pending.Workflow]
	g, ok := p.Gates[pending.Gate]
	if !ok || g.Kind != kernel.AssessKind {
		return AssessResult{}, fmt.Errorf("gate %s of workflow %s is not an assess gate under policy %s", pending.Gate, pending.Workflow, p.Revision)
	}
	skill, err := p.Skill(control, g.Skill)
	if err != nil {
		return AssessResult{}, err
	}
	sr, err := kernel.ParseSkillRisk(skill)
	if err != nil || !sr.Declares() {
		return AssessResult{}, fmt.Errorf("assess skill %s declares no levels in its front matter: %v", g.Skill, err)
	}
	raiser := p.Agents[s.Raiser(id)].Family
	entries, backupOf, _ := p.AssessCandidates(flow, p.Rosters[g.Roster], raiser)
	if len(entries) == 0 {
		return AssessResult{}, fmt.Errorf("%s: roster %q has no entry of a family other than the performers' and the raising agent's", pending.Gate, g.Roster)
	}
	repo, err := gate.Checkout(control, it.Member)
	if err != nil {
		return AssessResult{}, err
	}
	base, err := gitx.MainTip(repo, cmp.Or(p.Members[it.Member].Main, "main"))
	if err != nil {
		return AssessResult{}, err
	}
	timeout := 15 * time.Minute
	if g.Timeout != "" {
		if timeout, err = time.ParseDuration(g.Timeout); err != nil || timeout <= 0 {
			return AssessResult{}, fmt.Errorf("%s: invalid timeout", pending.Gate)
		}
	}
	out := AssessResult{Assessment: factory.Assessment{Moment: kernel.MomentRaise, Gate: pending.Gate, Workflow: pending.Workflow,
		Policy: p.Revision, Base: base, InboxRevision: pending.Revision, Digest: pending.Digest}}
	input := assessInput(p, it, pending, g, skill, sr, base)
	slot, err := gate.AcquireReview(ctx, p.Driver.ReviewLimit())
	if err != nil {
		return out, err
	}
	defer slot.Close()
	host, _ := os.Hostname()
	resets := waitsOn(s, host)
	seated := map[string]bool{}
	for _, agent := range entries {
		seat := cmp.Or(backupOf[agent], agent)
		if seated[seat] {
			continue
		}
		if reset, err := time.Parse(time.RFC3339, resets[agent]); err == nil && reset.After(time.Now()) {
			continue
		}
		release, err := runner.Sessions.Acquire(ctx, agent, p.Driver.ReviewLimit(), p.Agents[agent].MaxParallel)
		if err != nil {
			return out, err
		}
		a, raw, err := runner.assessAttempt(ctx, f, p, repo, base, agent, input, timeout, it.ID)
		release()
		if err != nil {
			return out, err
		}
		if of := backupOf[agent]; of != "" {
			a.Fallback, a.InsteadOf = true, of
		}
		out.Attempts = append(out.Attempts, a)
		if a.Result == "wait" {
			continue
		}
		seated[seat] = true
		v, findings := parseAssessment(raw, sr)
		x := &out.Assessment
		x.Level, x.Reason, x.Factors, x.Defect, x.Findings = v.Level, v.Reason, v.Factors, v.Defect, findings
		x.Judge, x.Family, x.Session, x.Prompt, x.Context, x.Output = a.Agent, a.Family, a.Session, a.Prompt, a.Context, a.Output
		break
	}
	if err := f.RecordAssessment(s, id, out.Assessment, out.Attempts); err != nil {
		return out, err
	}
	return out, nil
}

func assessInput(p *policy.Policy, it *factory.Item, pending factory.Assessing, g kernel.Gate, skill string, sr kernel.SkillRisk, base string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Story %s in %s: %s\nWorkflow %s gate %s (assess) at raise, inbox revision %d (sha256 %s)\nPolicy %s\nMember main at %s\n",
		it.ID, it.Member, it.Fields["title"], pending.Workflow, pending.Gate, pending.Revision, pending.Digest, p.Revision, base)
	if c := p.ConstitutionPrompt(it.Member); c != "" {
		fmt.Fprintf(&b, "Constitution in force (applied policy %s):\n", p.Revision)
		b.WriteString(c)
	}
	b.WriteString(kernel.KernelPrinciplesPrompt())
	fmt.Fprintf(&b, "Assess skill %s (levels %s; factors %s):\n%s\n", g.Skill, strings.Join(sr.Levels, ", "), strings.Join(sr.Factors, ", "), skill)
	probe := *it
	probe.Criteria = factory.Criteria(p.Shapes[it.Kind], it.Fields)
	writeStory(&b, &probe)
	if sr.Paths != "" {
		fmt.Fprintf(&b, "Likely-touched paths (section %q):\n%s\n", sr.Paths, likelyPaths(it, sr.Paths))
	}
	fmt.Fprintf(&b, "The working directory is a clean read-only checkout of the member's main at %s.\n", base)
	return b.String()
}

func likelyPaths(it *factory.Item, heading string) string {
	if v := strings.TrimSpace(it.Fields[kernel.SectionField(heading)]); v != "" {
		return v
	}
	var out []string
	in := false
	for line := range strings.SplitSeq(it.Fields["body"], "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			in = kernel.SectionField(h) == kernel.SectionField(heading)
			continue
		}
		if in {
			out = append(out, line)
		}
	}
	return cmp.Or(strings.TrimSpace(strings.Join(out, "\n")), "(none named)")
}

func (runner Runner) assessAttempt(parent context.Context, f gate.Blobs, p *policy.Policy, repo, base, agent, input string, timeout time.Duration, id string) (factory.ReviewAttempt, []byte, error) {
	a := p.Agents[agent]
	v := factory.ReviewAttempt{Agent: agent, Family: a.Family, Session: id + "-" + rand.Text(), Result: "wait", Exit: -1, Unavailable: a.Unavailable}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	contextText := fmt.Sprintf("Session %s agent %s family %s launcher %q\n%s", v.Session, agent, a.Family, a.Launch, input)
	prompt := assessInstructions + "Return the assessment on stdout only. Do not write any file.\n" + contextText
	var err error
	if v.Prompt, err = f.PutBlob([]byte(prompt)); err != nil {
		return v, nil, err
	}
	if v.Context, err = f.PutBlob([]byte(contextText)); err != nil {
		return v, nil, err
	}
	var raw []byte
	err = gate.Detached(ctx, repo, base, func(dir string) error {
		defer permissions(dir, true)
		if err := permissions(dir, false); err != nil {
			return err
		}
		s := Session{Name: v.Session, Agent: agent, Dir: dir, Launch: slices.Clone(a.Launch), Prompt: prompt,
			PromptDir: filepath.Dir(dir), Contract: assessContract}
		if a.Harness == "claude" {
			settings, err := hook.ReviewSettings(p, p.Members["self"].Origin)
			if err != nil {
				return err
			}
			if err := s.claudeSettings(settings); err != nil {
				return err
			}
		}
		var launchErr error
		raw, v.Exit, launchErr = runner.launch(ctx, s)
		if launchErr != nil {
			return launchErr
		}
		return gate.VerifyReadOnly(ctx, dir, base)
	})
	switch {
	case errors.Is(err, errUndeclaredVerdict):
		v.Cause, v.Tampered = "verdict", true
		v.Result = "pass"
		raw = []byte("tampering: a file was written beside the assessment checkout")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		v.Cause = "timeout"
	case v.Exit == 75:
		v.Cause, v.Reset = quota(raw)
	case PermanentLaunch(err):
		v.Cause = CauseExec
	case err != nil || v.Exit != 0 || ctx.Err() != nil:
		v.Cause = "launch"
		if cause, reset, ok := kernel.WaitLine(raw); ok {
			v.Cause, v.Reset = cause, reset
		} else if cause := a.Unavailable.Match(string(raw)); cause != "" {
			v.Cause = cause
		}
	default:
		v.Result = "pass"
	}
	if len(raw) == 0 && err != nil {
		raw = []byte(err.Error())
	}
	var putErr error
	v.Output, putErr = f.PutBlob(raw)
	return v, raw, putErr
}
