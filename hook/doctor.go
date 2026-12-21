package hook

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Doctor compares the applied policy's generated rules with the repository
// installation. It never installs, calls a model or executes a sample argv.
func Doctor(w io.Writer, o InstallOptions, probes []string) error {
	if err := checkRoot(o); err != nil {
		return err
	}
	m, err := readManifest(o.Root)
	if err != nil {
		return err
	}
	cfg, _, err := readSettings(settingsPath(o.Root))
	if err != nil {
		return err
	}
	perms, _ := cfg["permissions"].(map[string]any)
	visible, _ := json.Marshal(perms)
	fmt.Fprintf(w, "claude installed=%t; outside Satelle: repository permissions sha256:%x; autoMode not visible\n", m != nil, sha256.Sum256(visible))
	if o.Policy == nil {
		fmt.Fprintln(w, "No applied policy. No generated rules; see satelle help workflows.")
		if m != nil && m.Policy != "" {
			fmt.Fprintln(w, "stale manifest: no policy applied")
		}
		return nil
	}
	p := o.Policy
	rules, genErr := Generate(p, PolicyOrigin(p))
	if m == nil || genErr == nil && m.Policy != rules.Digest() || m.Harness != "claude" {
		fmt.Fprintf(w, "stale or missing manifest for %s; run satelle install --harness claude\n", p.Revision)
	}
	if m == nil {
		m = &Manifest{}
	}
	allow, deny := strs(perms["allow"]), strs(perms["deny"])
	d := diagnosis{w, rules, m, allow, deny, genErr != nil}
	if !d.failed {
		d.checkInstallation(o.Root, p, o.Origin)
	}
	conflict := false
	diagnose := func(label, template string) {
		if d.commandVerdict(label, template) {
			conflict = true
		}
	}
	for _, wf := range slices.Sorted(maps.Keys(p.Workflows)) {
		stations := p.Workflows[wf].Stations
		for _, name := range slices.Sorted(maps.Keys(stations)) {
			st := stations[name]
			commands := st.Commands
			if st.Command != "" && !slices.Contains(commands, st.Command) {
				commands = append(slices.Clone(commands), st.Command)
			}
			for _, cmd := range commands {
				label := wf + "/" + name + " " + cmd
				tmpls := Templates(p, PolicyOrigin(p), p.Workflows[wf], cmd)
				if len(tmpls) == 0 {
					tmpls = []string{""}
				}
				for _, tmpl := range tmpls {
					if agent := p.Agents[st.Agent]; agent.Harness != "" && agent.Harness != "claude" {
						fmt.Fprintf(w, "%s argv=%q unverified: %s has no verified project rules\n", label, tmpl, agent.Harness)
						continue
					}
					diagnose(label, tmpl)
				}
			}
		}
	}
	for _, probe := range probes {
		diagnose("probe", probe)
	}
	SessionContext(w, p)
	if genErr != nil {
		return genErr
	}
	if conflict {
		return errors.New("conflicting Claude permissions")
	}
	return nil
}

func owns(entries []Entry, rule string) bool {
	return slices.ContainsFunc(entries, func(e Entry) bool { return e.Rule == rule })
}

func matchesArgv(rule, sample string) bool {
	return rule == "Bash" || rule == "Bash(*)" || denyMatches(rule, sample)
}

type diagnosis struct {
	w           io.Writer
	rules       Rules
	m           *Manifest
	allow, deny []string
	failed      bool
}

func (d diagnosis) checkInstallation(root string, p *policy.Policy, origin string) {
	w, rules := d.w, d.rules
	launch, err := Generate(p, origin)
	if err != nil {
		fmt.Fprintln(w, "launch autoMode settings not generated:", err)
		launch = rules
	}
	fmt.Fprintf(w, "applied %s; allow %d/%d, allow prose %d/%d bytes\n", rules.Revision, len(rules.Allow), MaxAllow, len(strings.Join(launch.AutoMode.Allow[1:], "")), MaxProseByte)
	credentials, err := hostCredentials(root)
	if err != nil {
		fmt.Fprintln(w, "factory boundary unreadable:", err)
	}
	expected, _ := launchSettingsBytes(launch, credentials)
	path := filepath.Join(root, ".satelle", "runtime", "harness", rules.Revision, "claude-settings.json")
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, expected) {
		fmt.Fprintln(w, "stale or missing inline autoMode settings:", path)
	}
	inline, _ := json.Marshal(map[string]any{"autoMode": launch.AutoMode})
	fmt.Fprintf(w, "claude --settings '%s'\n", strings.ReplaceAll(string(inline), "'", `'\''`))
	for _, e := range rules.Allow {
		if !slices.Contains(d.allow, e.Rule) {
			fmt.Fprintln(w, "stale allow:", e.Rule)
		}
	}
	for _, rule := range rules.Deny {
		if !slices.Contains(d.deny, rule) {
			fmt.Fprintln(w, "stale deny:", rule)
		} else if !slices.Contains(d.m.Deny, rule) {
			fmt.Fprintln(w, "overlapping hand deny:", rule)
		}
	}
	for _, e := range d.m.Allow {
		if !slices.Contains(rules.Allow, e) {
			fmt.Fprintln(w, "stale manifest entry:", e.Rule)
		}
	}
}

// commandVerdict reports a sample and returns whether permission rules conflict.
func (d diagnosis) commandVerdict(label, template string) bool {
	w, rules := d.w, d.rules
	conflict := false
	pattern, err := Pattern(template)
	if err != nil {
		fmt.Fprintf(w, "%s unverified: %v\n", label, err)
		return false
	}
	sample := strings.ReplaceAll(pattern, "*", "x")
	granted, blocked, hand := "", "", ""
	for _, e := range rules.Allow {
		if matchesArgv(e.Rule, sample) {
			granted = e.Rule
			break
		}
	}
	for _, a := range d.allow {
		if matchesArgv(a, sample) && !owns(d.m.Allow, a) {
			hand = a
			fmt.Fprintf(w, "%s overlapping hand allow: %s\n", label, a)
		}
	}
	for _, d := range append(slices.Clone(NeverDeny), d.deny...) {
		if matchesArgv(d, sample) {
			blocked = d
			break
		}
	}
	verdict, rule := "would-prompt", "no applied allow rule"
	switch {
	case blocked != "":
		verdict, rule = "blocked", blocked
		if granted != "" || slices.ContainsFunc(d.allow, func(a string) bool { return matchesArgv(a, sample) }) {
			conflict = true
			rule += " (error: allowed and denied; deny wins)"
		}
	case d.failed:
		verdict, rule = "unverified", "generation failed"
	case granted != "":
		verdict, rule = "would-allow", granted
	case hand != "":
		verdict, rule = "would-allow", "hand rule "+hand
	}
	fmt.Fprintf(w, "%s argv=%q %s: %s\n", label, sample, verdict, rule)

	return conflict
}

var sessionStartHooks = map[string]bool{"claude": true}

func SessionContext(w io.Writer, p *policy.Policy) {
	harnesses := p.RequiredHarnesses()
	audiences := []string{""}
	for _, m := range slices.Sorted(maps.Keys(p.Members)) {
		if kernel.ConstitutionPath(m) != kernel.FactoryConstitution {
			audiences = append(audiences, m)
		}
	}
	fmt.Fprintln(w, "session-start context (satelle help hooks):")
	for _, h := range harnesses {
		if !sessionStartHooks[h] {
			fmt.Fprintf(w, "  %s: no session-start hook in this build (stage 15), so its sessions get no constitution at session start; run satelle constitution [--member M] there\n", h)
			continue
		}
		limit := p.Hooks[h].ContextLimitBytes
		if limit > 0 {
			fmt.Fprintf(w, "  %s: Satelle's lines then the constitution, at session start and after compaction; context limit %d bytes ([hooks.%s] context_limit_bytes)\n", h, limit, h)
		} else {
			fmt.Fprintf(w, "  %s: Satelle's lines then the constitution, at session start and after compaction; no context limit declared ([hooks.%s] context_limit_bytes), and none is assumed\n", h, h)
		}
		fmt.Fprintf(w, "    orchestrator: its brief (role, scratch rule, allow, soft_deny, never-list) from the applied policy and the stories held or waiting from the ledger, after Satelle's lines, at session start and after compaction; above the limit the story list is cut first\n")
		for _, m := range audiences {
			who := "factory"
			if m != "" {
				who = "member " + m
			}
			size := len(p.ConstitutionPrompt(m))
			switch {
			case limit <= 0:
				fmt.Fprintf(w, "    %s: composed constitution %d bytes\n", who, size)
			case size < limit:
				fmt.Fprintf(w, "    %s: composed constitution %d bytes, headroom %d bytes for Satelle's own lines\n", who, size, limit-size)
			default:
				fmt.Fprintf(w, "    %s: composed constitution %d bytes, %d bytes over the limit before Satelle's own lines: the hook gives an index naming the files and satelle constitution instead\n", who, size, size-limit)
			}
		}
	}
}
