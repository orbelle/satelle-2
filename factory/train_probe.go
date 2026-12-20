package factory

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// Isolation probes (SPEC 14): a candidate whose enforced gates rejected
// its revision is rebuilt without one story at a time, and each rebuild's
// gates run on it. Each probe's result is recorded as it finishes, so a
// probe that waits for the host gate slot resumes on the next sweep after
// the probes already done, never from the first again.

const (
	// OpProbeResult is one gate result of an isolation probe's revision:
	// the check result, the story the probe leaves out and the failed
	// candidate revision it isolates. It is not a gate.result of the
	// candidate: the candidate's own results stay the failing ones.
	OpProbeResult = "gate.probe"
	// OpTrainStarved is the andon-class event of a candidate whose
	// isolation probe waited past its gates' timeout for the gate slot:
	// it names the probe, the story it rebuilds without and the slot's
	// holder, so a person can see what starves the train.
	OpTrainStarved = "train.starved"
)

// DefaultGateTimeout is a check gate's timeout when it declares none.
const DefaultGateTimeout = 15 * time.Minute

// GatesTimeout is the longest timeout among the named gates (a gate
// without one counts DefaultGateTimeout; an invalid one is skipped).
func GatesTimeout(gates map[string]kernel.Gate, names []string) time.Duration {
	var out time.Duration
	for _, name := range names {
		d := DefaultGateTimeout
		if g := gates[name]; g.Timeout != "" {
			parsed, err := time.ParseDuration(g.Timeout)
			if err != nil || parsed <= 0 {
				continue
			}
			d = parsed
		}
		out = max(out, d)
	}
	if out == 0 {
		out = DefaultGateTimeout
	}
	return out
}

type TrainProbe struct {
	Without  string   `json:"without,omitempty"`
	Alone    string   `json:"alone,omitempty"`
	Stories  []string `json:"stories"`
	Failed   string   `json:"failed,omitempty"` // the candidate revision it isolates
	Revision string   `json:"revision,omitempty"`
	Result   string   `json:"result"`
	Failing  []string `json:"failing,omitempty"`
	Outputs  []string `json:"outputs,omitempty"`
	Why      string   `json:"why,omitempty"`
}

func (p TrainProbe) Story() string {
	return cmp.Or(p.Without, p.Alone)
}

func (p TrainProbe) Label() string {
	return ProbeLabel(p.Story(), p.Alone != "")
}

func ProbeLabel(story string, alone bool) string {
	if alone {
		return story + " alone"
	}
	return "without " + story
}

func (p TrainProbe) FailsAlone() bool {
	return p.Alone != "" && p.Result != "" && p.Result != "pass"
}

func FailingTests(results []CheckResult) []string {
	var out []string
	for _, r := range results {
		if r.Result != "reject" || r.Mode != kernel.Enforce {
			continue
		}
		before := len(out)
		for _, f := range r.Findings {
			if f.Flake || f.Quarantined {
				continue
			}
			name := f.ID
			if f.Test != "" {
				name = strings.TrimSpace(f.Location + " " + f.Test)
			}
			if name != "" && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		if len(out) == before && !slices.Contains(out, "gate "+r.Gate) {
			out = append(out, "gate "+r.Gate)
		}
	}
	return out
}

func SharedFailures(probes []TrainProbe) []string {
	var shared []string
	for i, p := range probes {
		failing := p.Failing
		if p.Result == "unbuilt" {
			failing = []string{"the merge onto the base"}
		}
		if i == 0 {
			shared = slices.Clone(failing)
			continue
		}
		shared = slices.DeleteFunc(shared, func(name string) bool { return !slices.Contains(failing, name) })
	}
	return shared
}

func (t *Train) AloneProbes() []TrainProbe {
	var out []TrainProbe
	for _, p := range t.ProbesOf() {
		if p.Alone != "" {
			out = append(out, p)
		}
	}
	return out
}

func (t *Train) pendingAlone() bool {
	for _, p := range t.AloneProbes() {
		if p.FailsAlone() && slices.Contains(t.Stories, p.Alone) {
			return true
		}
	}
	return false
}

// TrainStarved is a candidate whose isolation probe waited past its gates'
// timeout: the story the probe rebuilds without, the slot's holder then,
// when the wait began, when it was found starved and the timeout it passed.
type TrainStarved struct {
	Without string
	Alone   bool
	Holder  string
	Since   time.Time
	At      time.Time
	Timeout string
}

// ProbeResult is the evidence of an OpProbeResult event.
type ProbeResult struct {
	CheckResult
	Without   string `json:"without,omitempty"`
	Alone     string `json:"alone,omitempty"`
	Candidate string `json:"candidate"`
}

// endIsolation forgets the probes of a failed revision that is no longer
// the candidate's.
func (t *Train) endIsolation() {
	t.Probes = nil
	t.endProbeWait()
}

func (t *Train) endProbeWait() {
	t.Probing, t.ProbingAlone, t.Starved = "", false, nil
}

func (t *Train) ProbingLabel() string {
	return ProbeLabel(t.Probing, t.ProbingAlone)
}

// ProbesOf is the probes recorded for the candidate's failed revision.
func (t *Train) ProbesOf() []TrainProbe {
	if t == nil || t.Failed == "" {
		return nil
	}
	var out []TrainProbe
	for _, p := range t.Probes {
		if p.Failed == t.Failed {
			out = append(out, p)
		}
	}
	return out
}

// isolating reports whether the candidate's current revision failed and
// isolation runs on it.
func (t *Train) isolating() bool {
	return t != nil && t.Failed != "" && t.Failed == t.Revision
}

// trainProbed records one finished isolation probe: each gate result of
// its revision as an OpProbeResult, then the probe on the candidate, which
// ends the probe's wait. The results are checked as a tested step's are,
// against the probe's revision on the candidate's base; a probe that
// waited has no result to record. A probe already recorded records
// nothing again.
func (s *State) trainProbed(it *Item, flow kernel.Flow, st kernel.Station, step TrainStep, record func(map[string]any)) error {
	t := it.Train
	p := step.Probe
	switch {
	case !t.isolating():
		return fmt.Errorf("%s isolates no failed revision; a probe has nothing to isolate", it.ID)
	case p == nil:
		return errors.New("a probed step carries its probe")
	case (p.Without == "") == (p.Alone == ""):
		return errors.New("a probe either leaves one story out or builds one story alone")
	case !slices.Contains(t.Stories, p.Story()):
		return fmt.Errorf("%s is not in candidate %s", p.Story(), it.ID)
	}
	for _, done := range t.ProbesOf() {
		if done.Without == p.Without && done.Alone == p.Alone {
			return errUnchanged
		}
	}
	if p.Alone != "" {
		if err := t.aloneDue(); err != nil {
			return err
		}
		if !slices.Equal(p.Stories, []string{p.Alone}) {
			return fmt.Errorf("the probe of %s alone builds %v", p.Alone, p.Stories)
		}
	} else {
		rest := slices.DeleteFunc(slices.Clone(t.Stories), func(id string) bool { return id == p.Without })
		if !slices.Equal(p.Stories, rest) {
			return fmt.Errorf("the probe without %s builds %v, the candidate without it is %v", p.Without, p.Stories, rest)
		}
	}
	if p.Failed != "" && p.Failed != t.Failed {
		return fmt.Errorf("the probe isolates %s, the candidate's failed revision is %s", short(p.Failed), short(t.Failed))
	}
	switch p.Result {
	case "unbuilt":
		if len(step.Results) != 0 || p.Why == "" {
			return errors.New("an unbuilt probe says why and has no gate results")
		}
	case "pass", "reject":
		if !commitShape.MatchString(p.Revision) {
			return errors.New("a probe records its full rebuilt revision")
		}
		if len(step.Results) != len(st.Gates) {
			return errors.New("incomplete probe checks")
		}
		ok := true
		for i, r := range step.Results {
			name := st.Gates[i]
			g, declared := s.Policy.Gates[name]
			mode := kernel.EffectiveMode(kernel.Mode(s.Policy.Mode), flow.Mode, st.Mode, g.Mode)
			if !declared || g.Kind != "check" || r.Kind != "check" || r.Gate != name || r.Mode != mode ||
				r.Policy != s.Policy.Revision || r.Revision != p.Revision ||
				r.Base != t.Base || !blobName.MatchString(r.GateDigest) || !blobName.MatchString(r.Output) {
				return fmt.Errorf("invalid probe evidence for gate %q", r.Gate)
			}
			switch r.Result {
			case "pass":
			case "reject":
				if mode == kernel.Enforce {
					ok = false
				}
			default:
				return fmt.Errorf("a probe records finished gate results, not %q (a waiting probe records a wait)", r.Result)
			}
		}
		if ok != (p.Result == "pass") {
			return fmt.Errorf("the probe says %s, its enforced gates say otherwise", p.Result)
		}
	default:
		return fmt.Errorf("unknown probe result %q", p.Result)
	}
	members := map[string]string{}
	for _, id := range p.Stories {
		members[id] = t.Revisions[id]
	}
	for _, r := range step.Results {
		r.Members = members
		s.record("satelle", OpProbeResult, it.ID, it.Station, mustJSON(ProbeResult{CheckResult: r, Without: p.Without, Alone: p.Alone, Candidate: t.Failed}))
	}
	done := *p
	done.Failed, done.Stories, done.Outputs, done.Failing = t.Failed, slices.Clone(p.Stories), slices.Clone(p.Outputs), FailingTests(step.Results)
	ev := map[string]any{"story": p.Story(), "stories": p.Stories, "revision": p.Revision, "result": p.Result, "failed": t.Failed, "failing": done.Failing}
	if p.Alone != "" {
		ev["alone"] = true
	}
	record(ev)
	t.Probes = append(t.Probes, done)
	t.endProbeWait()
	it.CheckWait = nil
	return nil
}

func (t *Train) aloneDue() error {
	without := map[string]TrainProbe{}
	for _, p := range t.ProbesOf() {
		if p.Without != "" {
			without[p.Without] = p
		}
	}
	for _, id := range t.Stories {
		p, ok := without[id]
		switch {
		case !ok:
			return fmt.Errorf("the candidate has no recorded probe without %s; each story is rebuilt alone only after every probe without one story", id)
		case p.Result == "pass":
			return fmt.Errorf("the candidate passes without %s; no story is rebuilt alone", id)
		}
	}
	return nil
}

// trainStarved records, once per probe wait, that the candidate's
// isolation probe has waited for the gate slot longer than its gates'
// timeout with no result: one andon-class OpTrainStarved event naming the
// probe, the story it rebuilds without and the slot's holder. The
// candidate stays as it is; the next probe result, or anything that ends
// the isolation, clears it.
func (s *State) trainStarved(it *Item, st kernel.Station, step TrainStep, now time.Time) error {
	t := it.Train
	w := it.CheckWait
	switch {
	case !t.isolating() || t.Probing == "" || w == nil || w.Gate != "":
		return fmt.Errorf("%s has no isolation probe waiting", it.ID)
	case step.Story != t.Probing || step.Alone != t.ProbingAlone:
		return fmt.Errorf("the waiting probe of %s is %s, not %s", it.ID, t.ProbingLabel(), ProbeLabel(step.Story, step.Alone))
	case t.Starved != nil:
		return errUnchanged
	}
	timeout := GatesTimeout(s.Policy.Gates, st.Gates)
	waited := now.Sub(w.Since)
	if waited < timeout {
		return fmt.Errorf("the probe without %s has waited %s, within its gates' timeout %s", step.Story, waited.Round(time.Second), timeout)
	}
	holder := step.Holder
	if holder == "" {
		holder = "unknown"
	}
	s.record("satelle", OpTrainStarved, it.ID, it.Station, mustJSON(map[string]any{
		"class": "andon", "candidate": it.ID, "failed": t.Failed, "story": step.Story, "alone": step.Alone, "holder": holder,
		"since": w.Since.UTC().Format(time.RFC3339Nano), "waited": waited.Round(time.Second).String(),
		"timeout": timeout.String(), "why": step.Why}))
	t.Starved = &TrainStarved{Without: step.Story, Alone: step.Alone, Holder: holder, Since: w.Since, At: now, Timeout: timeout.String()}
	return nil
}
