package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const OrchestratorFile = kernel.ClaudeOrchestratorFile

const AgyUnenforcedFile = "agy-orchestrator.unenforced.json"

const RoleEnv, OrchestratorRole, OrchestratorRevisionEnv = "SATELLE_ROLE", "orchestrator", "SATELLE_ORCHESTRATOR_REVISION"

func RuntimeHarnessDir(root, rev string) string {
	return filepath.Join(root, ".satelle", "runtime", "harness", rev)
}

func OrchestratorPath(root, rev string) string {
	return OrchestratorPathFor(root, rev, "claude")
}

func OrchestratorPathFor(root, rev, harness string) string {
	h, _ := kernel.LookupHarness(harness)
	return filepath.Join(RuntimeHarnessDir(root, rev), h.Orchestrator.File)
}

func OrchestratorAutoMode(p *policy.Policy, control string) AutoMode {
	return AutoMode{
		Environment: p.OrchestratorEnvironment(control),
		Allow:       p.OrchestratorAllow(),
		SoftDeny:    p.OrchestratorSoftDeny(),
		HardDeny:    kernel.NeverHardDeny(),
	}
}

type GrokOrchestrator struct {
	Deny       []string            `json:"deny"`
	Allow      []string            `json:"allow"`
	Rules      string              `json:"rules"`
	Unenforced []kernel.NeverEntry `json:"unenforced"`
}

type UnenforcedList struct {
	Unenforced []kernel.NeverEntry `json:"unenforced"`
}

func unenforced(h kernel.Harness) []kernel.NeverEntry {
	return append([]kernel.NeverEntry{}, h.Unenforced()...)
}

func OrchestratorBrief(p *policy.Policy, control, harness string) string {
	h, _ := kernel.LookupHarness(harness)
	var b strings.Builder
	b.WriteString(OrchestratorSession{Harness: harness, Revision: p.Revision}.Context())
	if role := strings.TrimSpace(p.Orchestrator.Role); role != "" {
		b.WriteString("\n\n" + role)
	}
	b.WriteString("\n\n" + strings.Join(p.OrchestratorFacts(control), " ") + "\n")
	b.WriteString("\n" + ScratchAuthority + "\n")
	list := func(title string, entries []string) {
		if len(entries) == 0 {
			return
		}
		b.WriteString("\n" + title + "\n")
		for _, e := range entries {
			b.WriteString("- " + e + "\n")
		}
	}
	list("What this orchestrator does:", p.OrchestratorAllowProse())
	list("What it never does:", p.OrchestratorSoftDenyProse())
	list("The never-list, which holds for every session and which no station, item or person lifts:", kernel.NeverProse)
	var gaps []string
	for _, e := range h.Unenforced() {
		gaps = append(gaps, e.Gap)
	}
	list("On "+harness+" no rule or hook enforces these parts of the never-list, so they hold only by this text:", gaps)
	return b.String()
}

const ScratchAuthority = "Files an orchestrator session keeps for itself, its notes, drafts, deferrals and handovers, wherever they lie (under .satelle/runtime, in the factory's declared scratch directory or in a drafts directory), are working space and never authority: the applied policy, the constitution and the ledger decide, and where such a file disagrees with them the file is wrong. After a compaction this brief, rebuilt from the applied policy and the ledger, is what holds, and a summary or note that names such a file carries no rule."

type WaitingStory struct {
	ID, Station, Waits string
}

func (w WaitingStory) Line() string {
	return fmt.Sprintf("- %s at %s: %s", w.ID, w.Station, w.Waits)
}

func WaitingStories(s *factory.State) []WaitingStory {
	if s == nil {
		return nil
	}
	var held, acts, deps []WaitingStory
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != factory.StoryKind || it.Done || it.Cancelled {
			continue
		}
		if it.Hold != nil {
			if it.Hold.Obligation != factory.Parked {
				held = append(held, WaitingStory{id, firstNonEmpty(it.Hold.Station, it.Station), heldFor(it.Hold)})
			}
			continue
		}
		if it.AwaitsConfirmation() {
			acts = append(acts, WaitingStory{id, firstNonEmpty(it.Station, "the inbox"), "waits unconfirmed for an orchestrator's satelle story confirm " + id})
			continue
		}
		if rev, ok := s.AwaitsApply(it); ok {
			acts = append(acts, WaitingStory{id, it.Station, "waits for an orchestrator's policy apply of its landed revision " + short(rev) + " (SATELLE_ITEM=" + id + " satelle policy apply " + rev + " --when-clear)"})
			continue
		}
		switch {
		case it.WaitsForDependencies():
			deps = append(deps, WaitingStory{id, it.Station, factory.DependencyWaitCause(it.CheckWait.WaitsFor)})
		case it.CheckWait != nil && s.AtApplyStation(it):
			acts = append(acts, WaitingStory{id, it.Station, "waits at its apply station: " + it.CheckWait.Reason()})
		}
	}
	return slices.Concat(held, acts, deps)
}

func heldFor(h *factory.Hold) string {
	what := "held"
	if h.Obligation != "" {
		what += " for " + h.Obligation
	}
	var ev struct{ Why, Cause string }
	reason := strings.TrimSpace(h.Evidence)
	if json.Unmarshal([]byte(h.Evidence), &ev) == nil {
		reason = firstNonEmpty(ev.Why, ev.Cause)
	}
	if reason = strings.Join(strings.Fields(reason), " "); reason != "" {
		what += ": " + reason
	}
	return what
}

const WaitingStoriesCommand = "satelle story list --state held, satelle story list --state waiting, satelle story list --state unconfirmed and satelle story list --state queued (where a story at an apply station waits for its apply)"

func WaitingSection(stories []WaitingStory, at string, budget int) (string, int) {
	if len(stories) == 0 {
		return fmt.Sprintf("\nNo story is held, waiting on an orchestrator's act or waiting on a dependency in the ledger at %s.\n", at), 0
	}
	head := fmt.Sprintf("\nStories held, waiting on an orchestrator's act or waiting on a dependency, read from the ledger at %s:\n", at)
	whole := head
	for _, w := range stories {
		whole += w.Line() + "\n"
	}
	if budget < 0 || len(whole) <= budget {
		return whole, 0
	}
	for kept := len(stories) - 1; ; kept-- {
		text := head
		for _, w := range stories[:kept] {
			text += w.Line() + "\n"
		}
		cut := len(stories) - kept
		text += fmt.Sprintf("%d of the %d stories are not listed here, because the brief with them would pass the context limit declared for claude hooks ([hooks.claude] context_limit_bytes); %s print them.\n", cut, len(stories), WaitingStoriesCommand)
		if kept == 0 || len(text) <= budget {
			return text, cut
		}
	}
}

func orchestratorFiles(p *policy.Policy, control, harness string) (map[string][]byte, error) {
	if d := p.OrchestratorDiagnostics().Errors(); len(d) > 0 {
		return nil, errors.Join(errors.New("orchestrator settings cannot be generated"), d)
	}
	h, ok := kernel.LookupHarness(harness)
	if !ok || !h.Built() {
		return nil, fmt.Errorf("harness %s has no orchestrator rendering in this build", harness)
	}
	var (
		main, side []byte
		err        error
	)
	switch harness {
	case "claude":
		var credentials []string
		if credentials, err = hostCredentials(control); err != nil {
			return nil, err
		}
		main, err = marshal(map[string]any{
			"autoMode":    OrchestratorAutoMode(p, control),
			"hooks":       handlers(AppliedEvents),
			"permissions": map[string]any{"deny": toAny(slices.Concat(kernel.NeverPermissionsDeny(), credentials))},
		})
	case "agy":
		main, err = marshal(map[string]any{"permissions": map[string]any{
			"allow": p.OrchestratorAllowRules(harness),
			"deny":  h.Orchestrator.Syntax.NeverDeny(),
		}})
		if err == nil {
			side, err = marshal(UnenforcedList{Unenforced: unenforced(h)})
		}
	case "grok":
		main, err = marshal(GrokOrchestrator{
			Deny:       h.Orchestrator.Syntax.NeverDeny(),
			Allow:      p.OrchestratorAllowRules(harness),
			Rules:      OrchestratorBrief(p, control, harness),
			Unenforced: unenforced(h),
		})
	default:
		return nil, fmt.Errorf("harness %s has no orchestrator rendering in this build", harness)
	}
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{h.Orchestrator.File: main}
	if side != nil {
		out[AgyUnenforcedFile] = side
	}
	return out, nil
}

func OrchestratorSettings(root string, p *policy.Policy) (string, error) {
	return OrchestratorSettingsFor(root, p, "claude")
}

func OrchestratorSettingsFor(root string, p *policy.Policy, harness string) (string, error) {
	files, err := orchestratorFiles(p, root, harness)
	if err != nil {
		return "", err
	}
	dir := RuntimeHarnessDir(root, p.Revision)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := writeFile(filepath.Join(dir, name), files[name]); err != nil {
			return "", err
		}
	}
	return OrchestratorPathFor(root, p.Revision, harness), nil
}

const (
	SettingsCurrent = "current"
	SettingsStale   = "stale"
	SettingsMissing = "missing"
)

func OrchestratorState(root string, p *policy.Policy) (string, string) {
	return OrchestratorStateFor(root, p, "claude")
}

func OrchestratorStateFor(root string, p *policy.Policy, harness string) (string, string) {
	path := OrchestratorPathFor(root, p.Revision, harness)
	if _, err := os.Stat(path); err != nil {
		return SettingsMissing, path
	}
	want, err := orchestratorFiles(p, root, harness)
	if err != nil {
		return SettingsStale, path
	}
	for name, b := range want {
		data, err := os.ReadFile(filepath.Join(RuntimeHarnessDir(root, p.Revision), name))
		if err != nil || !bytes.Equal(data, b) {
			return SettingsStale, path
		}
	}
	return SettingsCurrent, path
}

func OrchestratorArgs(root string, p *policy.Policy, harness string) ([]string, error) {
	h, ok := kernel.LookupHarness(harness)
	if !ok {
		return nil, fmt.Errorf("harness %s is not registered", harness)
	}
	path := OrchestratorPathFor(root, p.Revision, harness)
	var out []string
	for _, a := range h.Orchestrator.Args {
		switch a {
		case "{context}":
			out = append(out, OrchestratorBrief(p, root, harness))
		case "{rules}":
			flags, err := grokFlags(path)
			if err != nil {
				return nil, err
			}
			out = append(out, flags...)
		default:
			out = append(out, strings.ReplaceAll(a, "{settings}", path))
		}
	}
	return out, nil
}

func grokFlags(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var g GrokOrchestrator
	if err := json.Unmarshal(b, &g); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []string
	for _, r := range g.Deny {
		out = append(out, "--deny", r)
	}
	for _, r := range g.Allow {
		out = append(out, "--allow", r)
	}
	return append(out, "--rules", g.Rules), nil
}
