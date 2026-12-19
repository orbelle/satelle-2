package help

import (
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestEveryTopicIsShippedAndListed(t *testing.T) {
	entries, err := fs.ReadDir(files, "topics")
	if err != nil {
		t.Fatal(err)
	}
	var shipped []string
	for _, e := range entries {
		shipped = append(shipped, strings.TrimSuffix(e.Name(), ".md"))
	}
	if !slices.Equal(slices.Sorted(slices.Values(shipped)), slices.Sorted(slices.Values(Order))) {
		t.Fatalf("shipped %v, listed %v", shipped, Order)
	}
	// SPEC 4.2 names these topics; each must exist.
	for _, name := range []string{"start", "workflows", "gates", "judges", "packs", "jidoka", "kaikaku", "andon", "hooks", "sync", "commands"} {
		if _, ok := Lookup(name); !ok {
			t.Errorf("missing topic %s", name)
		}
	}
	for _, topic := range Topics() {
		if topic.Summary == "" || len(topic.Summary) > 110 {
			t.Errorf("%s: summary %q", topic.Name, topic.Summary)
		}
		if topic.Name != "commands" && !strings.Contains(topic.Body, "DIAGNOSTICS") {
			t.Errorf("%s: no diagnostics section", topic.Name)
		}
	}
	if _, ok := Lookup("../help"); ok {
		t.Fatal("looked up a path")
	}
	if o := Overview(); !strings.Contains(o, "satelle story new") || !strings.Contains(o, "global flags go before the command") {
		t.Fatalf("overview: %s", o)
	}
}

var grant = regexp.MustCompile(`satelle principal add (\S+) --kind (person|agent) --roles (\S+)`)

// examples returns a topic's TOML examples keyed by their path under .satelle/.
func examples(body string) map[string]string {
	out := map[string]string{}
	parts := strings.Split(body, "~~~")
	for i := 1; i < len(parts); i += 2 {
		block, ok := strings.CutPrefix(parts[i], "toml\n")
		if !ok {
			continue
		}
		first, rest, _ := strings.Cut(block, "\n")
		if name, ok := strings.CutPrefix(first, "# .satelle/"); ok {
			out[name] = rest
		}
	}
	return out
}

// Every example a topic gives is a policy the kernel accepts: it decodes
// strictly and validates with no error.
func TestTopicExamplesValidate(t *testing.T) {
	advisories := map[string][]string{
		"start":     {"no-process-route", "no-andon", "no-constitution"},
		"workflows": {"no-process-route", "no-andon", "no-constitution"},
	}
	for _, topic := range Topics() {
		files := examples(topic.Body)
		if len(files) == 0 {
			continue
		}
		fsys := fstest.MapFS{}
		for name, content := range files {
			fsys[name] = &fstest.MapFile{Data: []byte(content)}
		}
		if fsys["satelle.toml"] == nil {
			fsys["satelle.toml"] = &fstest.MapFile{Data: []byte("name = \"example\"\n")}
		}
		p, err := policy.LoadFS(fsys)
		if err != nil {
			t.Errorf("%s: %v", topic.Name, err)
			continue
		}
		// Validate as apply does: against the hub grants the topic documents
		// (satelle principal add lines), never as a nil-authority preview.
		auth := kernel.Authority{}
		for _, m := range grant.FindAllStringSubmatch(topic.Body, -1) {
			auth[m[1]] = kernel.Principal{Person: m[2] == "person", Roles: strings.Split(m[3], ",")}
		}
		ds := p.Diagnose(auth)
		if errs := ds.Errors(); len(errs) != 0 {
			t.Errorf("%s: %v (files %v)", topic.Name, errs, slices.Sorted(maps.Keys(files)))
		}
		if want, ok := advisories[topic.Name]; ok {
			var got []string
			for _, d := range ds.Warnings() {
				code, _, _ := strings.Cut(d.Message, ":")
				got = append(got, code)
			}
			if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
				t.Errorf("%s: advisories %v, the topic says %v", topic.Name, got, want)
			}
		}
	}
}

// D13: help start, help packs, help workflows, help jidoka and help commands
// match the binary and list each unbuilt station type.
func TestHelpTopicsMatchBinary(t *testing.T) {
	must := func(name string) string {
		t.Helper()
		topic, ok := Lookup(name)
		if !ok {
			t.Fatalf("missing topic %s", name)
		}
		return topic.Body
	}
	start := must("start")
	if strings.Contains(start, "Not yet: judge and approval gates") {
		t.Fatal("help start still claims judge and approval gates are not built")
	}
	for _, want := range []string{"check/judge/approval gates", "satelle attach", `action = "rebase"`, `action = "select"`, `wait = "..."`, "status (human frame"} {
		if !strings.Contains(start, want) {
			t.Errorf("help start missing %q", want)
		}
	}
	packs := must("packs")
	if strings.Contains(packs, "Packs: reference processes shipped in the binary as files you copy and own.") {
		t.Fatal("help packs still presents pack add as available")
	}
	for _, want := range []string{"not built yet", "jidoka-delivery", "release-train", "plan is not built yet", "Planned (not embedded in this build): starter"} {
		if !strings.Contains(packs, want) {
			t.Errorf("help packs missing %q", want)
		}
	}
	workflows := must("workflows")
	for _, want := range []string{"Declared outputs", "worktree = true", `action = "rebase"`, `action = "select"`, `wait = "..."`} {
		if !strings.Contains(workflows, want) {
			t.Errorf("help workflows missing unbuilt station type %q", want)
		}
	}
	// AC7: action = "rebase" is documented as built, with its merge of main.
	for _, want := range []string{`Built: action = "rebase"`, "merges it into story/<id>", "--force-with-lease", "git merge --abort", "driver.wait"} {
		if !strings.Contains(workflows, want) {
			t.Errorf("help workflows does not document the built rebase action: missing %q", want)
		}
	}
	if strings.Contains(workflows, "driver rebase and PR open/update are not built") || strings.Contains(start, "driver rebase and PR open/update are not built") {
		t.Error("help still claims the driver's rebase is not built")
	}
	commands := must("commands")
	for _, want := range []string{"satelle status                                 the human monitor frame", "satelle status --raw"} {
		if !strings.Contains(commands, want) {
			t.Errorf("help commands missing %q", want)
		}
	}
	if strings.Contains(must("jidoka"), "Holds in enforce mode and\nrecovery sessions are a later stage.") {
		t.Fatal("help jidoka still claims enforce-mode holds are unbuilt")
	}
}

// AC6 (sto_b609940b): help release documents select.workflow and its
// example rule names workflow delivery.
func TestReleaseTopicDocumentsSelectWorkflow(t *testing.T) {
	topic, ok := Lookup("release")
	if !ok {
		t.Fatal("no release topic")
	}
	for _, want := range []string{`select = { kind = "story", workflow = "delivery", station = "approved"`, "select.workflow", "ambiguous"} {
		if !strings.Contains(topic.Body, want) {
			t.Errorf("help release lacks %q", want)
		}
	}
}

// AC6 (x02 B7): help stories and help commands document story close and
// story cancel, and cancel is no longer listed as a later stage.
func TestHelpDocumentsCloseAndCancel(t *testing.T) {
	for _, name := range []string{"stories", "commands"} {
		topic, ok := Lookup(name)
		if !ok {
			t.Fatalf("missing topic %s", name)
		}
		for _, want := range []string{"satelle story close ID --landed REV --why REASON", "satelle story cancel ID --why REASON [--superseded-by OTHER | --landed-at COMMIT]"} {
			if !strings.Contains(topic.Body, want) {
				t.Errorf("help %s lacks %q", name, want)
			}
		}
	}
	commands, _ := Lookup("commands")
	_, later, ok := strings.Cut(commands.Body, "Later stages:")
	if !ok {
		t.Fatal("help commands lists no later stages")
	}
	later, _, _ = strings.Cut(later, "\n\n")
	if strings.Contains(later, "cancel") {
		t.Fatalf("help commands still lists cancel as a later stage: %s", later)
	}
}

// AC4: help release and help workflows document the [driver] Git identity,
// the forge marking a pull request merged under the pushing credential when
// the land push brings its head to main, the driver/bot credential needed for
// separate attribution, and the story title for driver-opened pull requests.
func TestHelpDocumentsDriverIdentityAndForgeLanding(t *testing.T) {
	for _, name := range []string{"release", "workflows"} {
		topic, ok := Lookup(name)
		if !ok {
			t.Fatalf("missing topic %s", name)
		}
		body := strings.Join(strings.Fields(topic.Body), " ")
		for _, want := range []string{
			"git_name", "git_email", "Satelle <satelle@localhost>", "never the host's git config",
			"marks", "merged by the account whose credential pushed",
			"driver/bot credential", "PR and land commands",
			"story title", "last commit subject",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("AC4: help %s missing %q", name, want)
			}
		}
	}
	release, _ := Lookup("release")
	if strings.Contains(release.Body, "nothing is merged on the forge") {
		t.Error("AC4: help release still claims nothing is merged on the forge")
	}
}

// AC2, AC3: [driver] git_name and git_email decode strictly from
// satelle.toml, and one without the other fails validation.
func TestDriverGitIdentityDecodes(t *testing.T) {
	load := func(toml string) *policy.Policy {
		t.Helper()
		p, err := policy.LoadFS(fstest.MapFS{"satelle.toml": &fstest.MapFile{Data: []byte("name = \"x\"\n[driver]\n" + toml)}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := load("git_name = \"Factory Bot\"\ngit_email = \"bot@factory.example\"\n")
	if n, e := p.Driver.GitIdentity(); n != "Factory Bot" || e != "bot@factory.example" {
		t.Fatalf("AC2: decoded %s <%s>", n, e)
	}
	p = load("git_name = \"Factory Bot\"\n")
	var found bool
	for _, d := range p.Diagnose(kernel.Authority{}).Errors() {
		found = found || strings.Contains(d.Message, "git_name and git_email must be set together")
	}
	if !found {
		t.Fatal("AC3: a lone git_name validates")
	}
}

// AC6: help release and help kaikaku show the land command through
// {scripts} and document the placeholder and SATELLE_SCRIPTS.
func TestHelpDocumentsScriptsPlaceholder(t *testing.T) {
	for _, name := range []string{"release", "kaikaku"} {
		topic, ok := Lookup(name)
		if !ok {
			t.Fatalf("no topic %s", name)
		}
		if !strings.Contains(topic.Body, `land = "sh {scripts}/land.sh`) || strings.Contains(topic.Body, `land = "sh .satelle/scripts/`) {
			t.Errorf("%s: example land command does not use {scripts}", name)
		}
		if !strings.Contains(topic.Body, "SATELLE_SCRIPTS") || strings.Count(topic.Body, "{scripts}") < 2 {
			t.Errorf("%s: {scripts} and SATELLE_SCRIPTS are not documented", name)
		}
	}
}

// AC7: satelle help gates documents resource on command checks and the slot
// rules; satelle help workflows documents [driver] max_reviewers.
func TestHelpDocumentsSlots(t *testing.T) {
	gates, _ := Lookup("gates")
	for _, want := range []string{"resource = \"go-test\"", "gates.<name>.resource", "Builtin checks (fields", "max_reviewers"} {
		if !strings.Contains(gates.Body, want) {
			t.Errorf("AC7: help gates lacks %q", want)
		}
	}
	workflows, _ := Lookup("workflows")
	if !strings.Contains(workflows.Body, "max_reviewers = 2") || !strings.Contains(workflows.Body, "never takes the host check slot") {
		t.Error("AC7: help workflows lacks [driver] max_reviewers")
	}
}

// AC5 (x02 C1, C3, C5): help release presents no unbuilt pack command as
// runnable, documents the detached check checkout under the driver's temp
// directory and the land command's inherited environment and credentials,
// and gives the land contract its own section covering control != member.
func TestHelpReleaseMatchesBinary(t *testing.T) {
	topic, ok := Lookup("release")
	if !ok {
		t.Fatal("no topic release")
	}
	body := topic.Body
	// C1: no line of the EXAMPLE runs satelle pack add.
	example := body[strings.Index(body, "\nEXAMPLE\n"):strings.Index(body, "\nDIAGNOSTICS\n")]
	for line := range strings.SplitSeq(example, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "satelle pack") {
			t.Errorf("help release EXAMPLE runs an unbuilt command: %q", line)
		}
	}
	if !strings.Contains(example, "satelle pack is not built in this build") {
		t.Error("help release EXAMPLE does not say satelle pack is not built")
	}
	// C3: the check checkout and the land command's environment.
	for _, want := range []string{"$TMPDIR/satelle-check-*/tree", "inherits satelle serve's own environment",
		"SSH agent", "credential helpers", "SATELLE_BRANCH"} {
		if !strings.Contains(body, want) {
			t.Errorf("help release missing %q", want)
		}
	}
	// C5: the land contract is its own section and covers control != member.
	contract, ok := strings.CutPrefix(body[strings.Index(body, "\nLAND CONTRACT\n"):], "\nLAND CONTRACT\n")
	if !ok {
		t.Fatal("help release has no LAND CONTRACT section")
	}
	contract = contract[:strings.Index(contract, "\nEXAMPLE\n")]
	for _, want := range []string{"Before:", "Command:", "Inherited environment and credentials:", "Must do:", "After:",
		"Factory layout (control != member)", "[members.NAME.commands] land", "satelle member add NAME"} {
		if !strings.Contains(contract, want) {
			t.Errorf("land contract missing %q", want)
		}
	}
}

// AC5 (x02 C4): help packs and every pack's example files separate the
// example files (satelle.toml, agents.toml) from the installation targets
// pack.toml lists.
func TestPacksSeparateExamplesFromInstallationTargets(t *testing.T) {
	topic, ok := Lookup("packs")
	if !ok {
		t.Fatal("no topic packs")
	}
	for _, want := range []string{"Installation targets and example files", "EXAMPLE FILES", "satelle.toml and agents.toml", "gemini and grok"} {
		if !strings.Contains(topic.Body, want) {
			t.Errorf("help packs missing %q", want)
		}
	}
	packs, err := fs.ReadDir(policy.Packs, "packs")
	if err != nil {
		t.Fatal(err)
	}
	files := regexp.MustCompile(`(?s)\nfiles = \[(.*?)\]`)
	for _, pack := range packs {
		dir := "packs/" + pack.Name()
		manifest, err := fs.ReadFile(policy.Packs, dir+"/pack.toml")
		if err != nil {
			t.Fatal(err)
		}
		m := files.FindSubmatch(manifest)
		if m == nil {
			t.Fatalf("%s: pack.toml lists no files", pack.Name())
		}
		for _, example := range []string{"satelle.toml", "agents.toml"} {
			if strings.Contains(string(m[1]), `"`+example+`"`) {
				t.Errorf("%s: pack.toml installs the example %s", pack.Name(), example)
			}
			data, err := fs.ReadFile(policy.Packs, dir+"/"+example)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(data), "# EXAMPLE FILE, not an installation target") {
				t.Errorf("%s/%s lacks the example header", pack.Name(), example)
			}
			// D13: no example promises an unbuilt doctor --live.
			if strings.Contains(string(data), "doctor --live") {
				t.Errorf("%s/%s cites the unbuilt doctor --live", pack.Name(), example)
			}
		}
	}
}

// AC4 (x02 C2): what satelle validate says of an unbuilt station agrees
// with help commands: serve holds the item once as not-built; neither
// claims items wait there forever.
func TestUnbuiltStationDiagnosticAgreesWithHelp(t *testing.T) {
	commands, _ := Lookup("commands")
	if !strings.Contains(commands.Body, "is held once (not-built), not waited on forever") {
		t.Fatal("help commands no longer says serve holds an unbuilt station once")
	}
	p := kernel.Process{
		Repository: kernel.Repository{Name: "demo", Members: map[string]kernel.Member{"self": {Commands: map[string]string{"test": "true"}}}},
		Workflows: map[string]kernel.Flow{"w": {Name: "w", Kind: "story", Prefix: "sto", Version: 1, Start: "s", Stations: map[string]kernel.Station{
			"s": {Action: "bogus", Next: "done"}, "done": {Terminal: true}}}},
	}
	errs := p.Diagnose(nil).Errors()
	if !strings.Contains(errs.Error(), "holds each item that reaches it once as not-built") || strings.Contains(errs.Error(), "wait here forever") {
		t.Fatalf("validate's consequence disagrees with serve: %v", errs)
	}
	for _, topic := range Topics() {
		if strings.Contains(topic.Body, "wait here forever") {
			t.Errorf("help %s claims items wait here forever", topic.Name)
		}
	}
}

// AC7 (sto_115d1d2e): help commands documents session adoption on a serve
// restart, the clean hand-over on SIGINT/SIGTERM and satelle serve --drain,
// and no longer says live sessions' leases lapse when serve stops.
func TestHelpCommandsDocumentsAdoptionHandoverAndDrain(t *testing.T) {
	topic, ok := Lookup("commands")
	if !ok {
		t.Fatal("missing topic commands")
	}
	for _, want := range []string{"adopts the live sessions", "renews their leases", "SIGINT, SIGTERM", "hands over",
		"satelle serve --drain", "runtime serve.pid", "with no serve running"} {
		if !strings.Contains(topic.Body, want) {
			t.Errorf("help commands missing %q", want)
		}
	}
	if strings.Contains(topic.Body, "leases lapse") {
		t.Error("help commands still says sessions' leases lapse when serve stops")
	}
}

// AC7: satelle help release, workflows and commands document post-land
// command stations, the driver's self-re-execution and its [driver]
// reload settings, and the driver build and ahead status of status and tui.
func TestHelpDocumentsPostLandReloadAndDriverBuild(t *testing.T) {
	for topic, wants := range map[string][]string{
		"release": {"POST-LAND COMMANDS", `action = "run"`, "{sha} is the landed revision", "never rolled back",
			"stories it carried are recorded done", "post-land (a post-land", `reload = ["binary"]`},
		"workflows": {"DRIVER SELF-RELOAD", `reload = ["binary", "policy"]`, "restart", "member", "between sweeps",
			"satelle version", "not tried\nagain until the file on disk changes", "original argv and environment", "adopts each handed-over session",
			`"run" (release-train`},
		"commands": {"[driver] reload", "re-executes itself between sweeps", "driver\n", ".satelle/runtime/driver.json",
			"whether the member's main is", "state current|behind|unknown", "same driver build line"},
	} {
		body, ok := Lookup(topic)
		if !ok {
			t.Fatalf("no topic %s", topic)
		}
		flat := strings.Join(strings.Fields(body.Body), " ")
		for _, want := range wants {
			if !strings.Contains(flat, strings.Join(strings.Fields(want), " ")) {
				t.Errorf("satelle help %s lacks %q", topic, want)
			}
		}
	}
}

// sto_10b5dbf6 AC7: satelle help workflows (DRIVER SELF-RELOAD), the
// kernel/process.go comment on Driver.Reload and docs/SPEC.md 22.1 state the
// new default (unset reload means binary and policy) and reload = [] as the
// opt-out, and no longer say unset never re-executes.
func TestReloadDefaultAndOptOutAreDocumented(t *testing.T) {
	topic, ok := Lookup("workflows")
	if !ok {
		t.Fatal("no workflows topic")
	}
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	_, after, _ := strings.Cut(topic.Body, "DRIVER SELF-RELOAD\n")
	section, _, _ := strings.Cut(after, "DIAGNOSTICS")
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	_, spec, _ := strings.Cut(read("../docs/SPEC.md"), "### 22.1 ")
	spec, _, _ = strings.Cut(spec, "\n### ")
	for where, c := range map[string]struct {
		body  string
		wants []string
	}{
		"help workflows":    {section, []string{`Unset reload means reload = ["binary", "policy"] (the default)`, "reload = [] to opt out: serve then never re-executes", "reload: binary, policy (default)"}},
		"kernel/process.go": {strings.ReplaceAll(read("../kernel/process.go"), "//", ""), []string{`Unset (nil, the default) reads as ["binary", "policy"]`, "reload = [] (empty, not nil) opts out and never re-executes"}},
		"docs/SPEC.md 22.1": {spec, []string{"*Reload is on by default.*", `An unset [driver] reload reads as ["binary", "policy"]`, "reload = [] opts out (serve never re-executes)", "reload: binary, policy (default)"}},
	} {
		body := flat(c.body)
		for _, want := range c.wants {
			if !strings.Contains(body, flat(want)) {
				t.Errorf("%s lacks %q", where, want)
			}
		}
		for _, stale := range []string{"Unset reload never re-executes", "Empty (the default) never re-executes", "leave reload unset to never re-execute"} {
			if strings.Contains(body, stale) {
				t.Errorf("%s still says %q", where, stale)
			}
		}
	}
}

// sto_b1a7c306 AC5: satelle help policy and docs/RUN.md state the order of a
// policy change, so the harness files are committed with the policy.
func TestPolicyHelpStatesTheOrderOfAPolicyChange(t *testing.T) {
	const order = "edit policy, install, validate, commit, merge, apply"
	topic, ok := Lookup("policy")
	if !ok || !strings.Contains(strings.Join(strings.Fields(topic.Body), " "), order) || !strings.Contains(topic.Body, "satelle install --harness claude") {
		t.Fatalf("satelle help policy must state %q", order)
	}
	run, err := os.ReadFile("../docs/RUN.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(strings.Fields(string(run)), " "), order) {
		t.Fatalf("docs/RUN.md must state %q", order)
	}
}

// AC7: satelle help hooks describes enforce, promotion and the refusal text,
// and no longer says the hooks run in observe mode only.
func TestHooksTopicDescribesPromotionAndRefusal(t *testing.T) {
	topic, ok := Lookup("hooks")
	if !ok {
		t.Fatal("no hooks topic")
	}
	if strings.Contains(topic.Body, "observe mode only") {
		t.Fatal("hooks help still says observe mode only")
	}
	for _, want := range []string{"PROMOTION", "10 runs over 3 items", "every would-refuse classified", "no false positive",
		"Satelle refused this write (rule no-lease)", "Why:", "Instead:", "satelle open ITEM", "refused", "hook-promotion"} {
		if !strings.Contains(topic.Body, want) {
			t.Errorf("hooks help lacks %q", want)
		}
	}
}

// AC5 (sto_d93bc230): help commands says one serve runs per factory per
// host and what a second one does.
func TestHelpCommandsDocumentsOneServePerFactory(t *testing.T) {
	topic, ok := Lookup("commands")
	if !ok {
		t.Fatal("missing topic commands")
	}
	body := strings.Join(strings.Fields(topic.Body), " ")
	for _, want := range []string{"One serve runs per factory per host", "runtime serve.lock", "with or without --once",
		"exits non-zero before its first sweep", "naming the running serve's pid", "satelle serve --drain",
		"satelle service restart when a unit runs it", "A reload keeps the claim"} {
		if !strings.Contains(body, want) {
			t.Errorf("help commands missing %q", want)
		}
	}
}

// sto_dc54c163 AC9: docs/SPEC.md 7, 9.3, 10.1 and appendix D say that hook
// observations live in the hub's observation log outside the hash chain,
// bound by observe.anchor events, which operations stay in the chain, and
// that replicas and agent sessions do not pull the log.
func TestObservationLogIsSpecified(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return flat(string(b))
	}
	section := func(doc, start string) string {
		_, after, ok := strings.Cut(doc, start)
		if !ok {
			t.Fatalf("no section %q", start)
		}
		body, _, _ := strings.Cut(after, " ## ")
		body, _, _ = strings.Cut(body, " ### ")
		return body
	}
	spec, appendix := read("../docs/SPEC.md"), read("../docs/SPEC-APPENDIX.md")
	for where, c := range map[string]struct {
		body  string
		wants []string
	}{
		"SPEC 7": {section(spec, "## 7. Machines, the hub and sync"), []string{
			"Hook observations live in an observation log at the hub, outside the hash chain",
			"observe.anchor", "What moves or would hold an item stays in the chain:",
			"refused) on a bound item", "would_refuse from gates and from satelle commit",
			"Replicas and agent sessions do not pull the log"}},
		"SPEC 9.3": {section(spec, "### 9.3 One fail-open rule"), []string{"appended to the hub's observation log (7), not to the chain"}},
		"SPEC 10.1": {section(spec, "### 10.1 Observe and enforce"), []string{"a hook's is a line in the hub's observation log",
			"satelle classify EVENT|OBSERVATION tp|fp"}},
		"appendix D": {section(appendix, "## Appendix D. Sync protocol"), []string{"**Observation log**", "runtime/observations/log.jsonl",
			"In the chain: refused on an item, would_refuse from gates and satelle commit", "observe.anchor",
			"replicas and agent sessions never pull it"}},
	} {
		for _, want := range c.wants {
			if !strings.Contains(c.body, flat(want)) {
				t.Errorf("%s lacks %q", where, want)
			}
		}
	}
}

// sto_a1782106 AC6: docs/SPEC.md, satelle help workflows and docs/RUN.md
// each state the [flow] open_limit key, what counts as open and who the
// limit applies to; the kernel's own default is none (asserted in
// policy/flow_test.go and factory/flow_test.go).
func TestOpenLimitIsDocumented(t *testing.T) {
	topic, ok := Lookup("workflows")
	if !ok {
		t.Fatal("no workflows topic")
	}
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for where, body := range map[string]string{
		"docs/SPEC.md":   read("../docs/SPEC.md"),
		"docs/RUN.md":    read("../docs/RUN.md"),
		"help workflows": topic.Body,
	} {
		body = flat(body)
		for _, want := range []string{"[flow]", "open_limit", "neither done nor cancelled", "parked", "agent principals", "flow.deferred", "no default"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", where, want)
			}
		}
	}
}

func TestAC6AC7HooksAndSpecStateTheFactoryBoundary(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	topic, ok := Lookup("hooks")
	if !ok {
		t.Fatal("no hooks topic")
	}
	b, err := os.ReadFile("../docs/SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	spec := flat(string(b))
	_, sec, ok := strings.Cut(spec, "### 9.7 The factory boundary")
	if !ok {
		t.Fatal("SPEC has no 9.7")
	}
	sec, _, _ = strings.Cut(sec, " ## ")
	for where, c := range map[string]struct {
		body  string
		wants []string
	}{
		"help hooks": {flat(topic.Body), []string{"BOUNDARY.", "outside-factory", "in every mode, observe included",
			"is not subject to observe promotion", "Inside the boundary every rule above", "keeps its mode",
			"refuse nothing and record nothing", "Host setup and work across factories are done from such a session",
			"satelle factory doctor --json", "never by reading the command text"}},
		"SPEC 9.7": {sec, []string{"enforced in every mode, observe included", "not subject to observe promotion",
			"Inside the boundary scope stays as it is", "never by parsing command text", "Satelle refuses and records nothing",
			"Host setup and work across factories are done from such a session"}},
	} {
		for _, want := range c.wants {
			if !strings.Contains(c.body, want) {
				t.Errorf("%s lacks %q", where, want)
			}
		}
	}
}

func TestAC6HelpGatesDocumentsCapacity(t *testing.T) {
	gates, ok := Lookup("gates")
	if !ok {
		t.Fatal("no topic gates")
	}
	for _, want := range []string{"role, timeout, mode, resource, capacity, rerun\n", `resource = "go-test", capacity = 4`, "capacity = N (1 to 16, beside resource)",
		"the first N waiters run at", "gates.<name>.capacity", "capacity without resource", "whose process dies frees its slot",
		"queue on go-test, 4 of 4 slots busy"} {
		if !strings.Contains(gates.Body, want) {
			t.Errorf("AC6: help gates lacks %q", want)
		}
	}
}

func TestAC2KaikakuExplainsHowATighteningRuleBecomesAnError(t *testing.T) {
	topic, ok := Lookup("kaikaku")
	if !ok {
		t.Fatal("no kaikaku topic")
	}
	for _, want := range []string{"COMPATIBILITY", "an error from release", "validate --candidate", "POLICY INVALID", "does not reload"} {
		if !strings.Contains(topic.Body, want) {
			t.Fatalf("kaikaku lacks %q", want)
		}
	}
}

func TestAC4AC5KaizenAndFlowAreDocumented(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	spec, err := os.ReadFile("../docs/SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	topics := map[string][]string{
		"workflows": {"[kaizen]", "improvement.due", "improvement.finding", "improvement.dropped", "improvement.merged", "improvement.deferred", "stale_age", "window"},
		"commands":  {"satelle flow [--json] [--window DURATION] [--since REV_OR_TIME]", "holder and every waiter", "origin = \"improvement\""},
		"stories":   {"origin = \"improvement\"", "never refuse anything"},
	}
	for name, wants := range topics {
		topic, ok := Lookup(name)
		if !ok {
			t.Fatalf("no %s topic", name)
		}
		for _, want := range wants {
			if !strings.Contains(flat(topic.Body), want) {
				t.Errorf("help %s lacks %q", name, want)
			}
		}
	}
	for _, want := range []string{"### 12.5 Kaizen", "improvement.finding", "[kaizen] repeat", "[flow] stale_age", "satelle flow [--json] [--since REV_OR_TIME]"} {
		if !strings.Contains(flat(string(spec)), want) {
			t.Errorf("docs/SPEC.md lacks %q", want)
		}
	}
}

func TestAC5HooksAndSpecDefineContainmentAsTheFactoryBoundaryWithNoOSSandbox(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	topic, ok := Lookup("hooks")
	if !ok {
		t.Fatal("no hooks topic")
	}
	b, err := os.ReadFile("../docs/SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sec, ok := strings.Cut(flat(string(b)), "### 9.7 The factory boundary")
	if !ok {
		t.Fatal("SPEC has no 9.7")
	}
	sec, _, _ = strings.Cut(sec, " ## ")
	later := []string{"push", "placeholder entries", ".bashrc", ".gitconfig", ".mcp.json", "satelle done", "build caches"}
	for where, c := range map[string]struct {
		body  string
		wants []string
	}{
		"help hooks": {flat(topic.Body), append([]string{"Containment is the factory boundary", "Satelle configures no OS sandbox",
			"watched by the tripwire", "hold no sandbox key", "A later story that configures an OS sandbox must first show"}, later...)},
		"SPEC 9.7": {sec, append([]string{"Containment is the factory boundary", "Satelle configures no OS sandbox",
			"Watched by the tripwire", "carry no sandbox key", "What a later sandbox story must solve first"}, later...)},
	} {
		for _, want := range c.wants {
			if !strings.Contains(c.body, want) {
				t.Errorf("%s lacks %q", where, want)
			}
		}
		for _, banned := range []string{"allowUnsandboxedCommands", "sandbox.enabled", "bubblewrap", "Shell containment is reported enforced"} {
			if strings.Contains(c.body, banned) {
				t.Errorf("%s still describes a generated sandbox (%q)", where, banned)
			}
		}
	}
}

func TestRiskelleAC12HelpStatesTheRiskDefaultAndHowToRemoveIt(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	topics := map[string][]string{
		"jidoka": {"RISK BY DEFAULT", "on by default", "A high story waits in the inbox returned", "no person is asked",
			"riskelle's Low and High are its own words", "To drop the riskelle check", "remove the pr station, set update's next = \"approval\"", "remove the intake station, set start = \"propose\"",
			"The kernel requires none of them"},
		"kaikaku": {"Risk by default", "intake -> propose", "To remove the check, drop riskelle from validate's gates",
			"To remove the assessment, remove the intake station and set start = \"propose\"", "A weakening finding still needs its second approval at either level"},
		"gates": {`report = "whole"`, "sets no item level and opens no request"},
	}
	for name, wants := range topics {
		topic, ok := Lookup(name)
		if !ok {
			t.Fatalf("no topic %s", name)
		}
		for _, want := range wants {
			if !strings.Contains(flat(topic.Body), want) {
				t.Errorf("help %s lacks %q", name, want)
			}
		}
	}
}

func TestAC4SyncSaysAPersonMaySeedFromAMachineSignedInByTheirOwnDeviceGrant(t *testing.T) {
	topic, ok := Lookup("sync")
	if !ok {
		t.Fatal("AC4: no sync topic")
	}
	body := strings.Join(strings.Fields(topic.Body), " ")
	for _, want := range []string{
		"A person may seed from a machine signed in by their own device grant",
		"approved it at /device for their own principal within 1h of a fresh sign-in",
		"naming the device grant, its host and its approval time",
		"approved by another account",
		"hub.seeded naming the archived head and the seeding principal, its grant kind (person or device) and host label",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC4: satelle help sync does not say %q", want)
		}
	}
}
