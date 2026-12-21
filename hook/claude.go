// Package hook implements the Claude Code hook protocol (SPEC 9, appendix
// E), the per-repository registration and the auto-mode generation. It
// decides nothing from files in the worktree: the policy is read at the
// applied revision through git, and the ledger through package factory.
//
// What a Claude Code PreToolUse hook sees, verified against the Claude Code
// hooks documentation (v2.1.347 era), and therefore what this package can and
// cannot do:
//
//   - File tools (Write, Edit, MultiEdit, NotebookEdit): tool_input.file_path
//     (notebook_path for NotebookEdit). The path is seen, never the bytes written.
//     These are the only calls pre-action refusal covers.
//   - Bash: tool_input.command, the shell text. Satelle does not parse shell for
//     meaning (SPEC 9.1), so every path a command writes is invisible here; shell
//     writes are caught by the after-action tripwire (stage 4) or not at all.
//   - Claude Code Mode: the only model-facing tool is REPL and its input is one
//     JavaScript source string in tool_input.code. The source is seen as text;
//     the paths it writes are not. Per the Code Mode documentation, tool calls the
//     script makes through the harness (Write, Bash, MCP tools) reach hooks again
//     under their usual tool names, so file-tool and Bash calls made from a
//     script are still seen individually; direct filesystem writes from the
//     script (node fs, child processes it spawns itself) are not. doctor --live
//     must confirm the REPL input field per Claude Code version (appendix E).
package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/worktree"
)

// Input is the part of Claude Code's hook stdin Satelle reads (fields are the
// documented ones: session_id, cwd, hook_event_name, source, prompt, tool_name,
// tool_input). Unknown fields are ignored: the harness adds fields over time.
type Input struct {
	SessionID string          `json:"session_id"`
	Cwd       string          `json:"cwd"`
	Event     string          `json:"hook_event_name"`
	Source    string          `json:"source"`
	Reason    string          `json:"reason"`
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
	ToolUseID string          `json:"tool_use_id"`
}

type toolInput struct {
	FilePath     string `json:"file_path"`
	NotebookPath string `json:"notebook_path"`
	Command      string `json:"command"`
	Code         string `json:"code"`
}

var (
	reString = func(key string) *regexp.Regexp {
		return regexp.MustCompile(`"` + key + `"\s*:\s*("(?:[^"\\]|\\.)*")`)
	}
	reSession, reCwd, reEvent, reTool = reString("session_id"), reString("cwd"), reString("hook_event_name"), reString("tool_name")
	reFile, reNotebook                = reString("file_path"), reString("notebook_path")
)

// recoverInput salvages a PreToolUse payload that is not valid JSON, typically
// a Write or Edit whose body was cut off by a size limit. The path of a file
// tool is in the first bytes, so a large write is still judged on its path
// instead of failing open as a gap. Only a payload that names a session, a file
// tool and a path is recovered.
func recoverInput(b []byte) (Input, bool) {
	str := func(re *regexp.Regexp) string {
		m := re.FindSubmatch(b)
		if m == nil {
			return ""
		}
		var s string
		if json.Unmarshal(m[1], &s) != nil {
			return ""
		}
		return s
	}
	in := Input{SessionID: str(reSession), Cwd: str(reCwd), Event: str(reEvent), ToolName: str(reTool)}
	ti := toolInput{FilePath: str(reFile), NotebookPath: str(reNotebook)}
	if in.SessionID == "" || !fileWriteTools[in.ToolName] || firstNonEmpty(ti.FilePath, ti.NotebookPath) == "" {
		return Input{}, false
	}
	in.ToolInput, _ = json.Marshal(ti)
	return in, true
}

// Env is what the binary supplies. Everything is a field so tests need no
// harness, home directory or network.
type Env struct {
	Root string // the session's checkout: its top level (physical path)
	// Project is the control repository's .satelle directory, whose runtime/
	// holds the ledger and the lease files. For a session in the control
	// checkout it is Root/.satelle; for a story worktree, the factory the
	// worktree's pointer names (package worktree).
	Project string
	// Control is the control repository's checkout, where the applied policy
	// is read with git show; "" means Root.
	Control string
	// Applied returns the applied policy revision, "" for a blank install:
	// cmd/satelle reads the revision policy apply recorded in the ledger.
	Applied func() (string, error)
	Host    string
	Now     func() time.Time
	// Launch is the item and epoch satelle open launched this session's
	// harness for (SATELLE_ITEM, SATELLE_EPOCH), zero when it was not
	// launched by open. A hook whose launch identity is not the lease of the
	// worktree it runs in never binds or renews it.
	Launch Launch
	// Probe is the nonce of a doctor --agents --live probe (SATELLE_PROBE):
	// the hook records the session it saw (runtime/probes/NONCE.json) and
	// does nothing else: it binds no lease and records no event.
	Probe        string
	Principal    string
	Member       string
	Item         string
	Budget       time.Duration
	Orchestrator OrchestratorSession
	Getenv       func(string) string
	Binary       string
	Version      string
	Harness      string
	SignedIn     func(*replica.Store) (string, error)
}

type OrchestratorSession struct {
	Harness, Revision string
}

func (o OrchestratorSession) Active() bool { return o.Harness != "" }

func (o OrchestratorSession) Context() string {
	rev := o.Revision
	if rev == "" {
		rev = "unknown"
	}
	return fmt.Sprintf("This session is the factory's orchestrator, started by satelle orchestrate on harness %s with the orchestrator settings of applied revision %s: it raises and routes work, launches and supervises agent sessions and the driver, and never performs a station's work itself.", o.Harness, short(rev))
}

// Launch is a launched session's identity.
type Launch struct {
	Item  string
	Epoch uint64
}

func (e Env) runtime() string { return filepath.Join(e.Project, "runtime") }

func (e Env) control() string {
	if e.Control != "" {
		return e.Control
	}
	return e.Root
}

// gapAfter is how long a session with no end event may be silent before the
// next SessionStart records it as a gap.
const gapAfter = 6 * time.Hour

// Handle runs one hook event and returns what to print on stdout. An error is
// not a refusal: the caller allows the action, records the gap and exits 0.
func Handle(e Env, event string, stdin []byte) ([]byte, error) {
	var in Input
	if err := json.Unmarshal(stdin, &in); err != nil {
		rec, ok := recoverInput(stdin)
		if !ok {
			return nil, fmt.Errorf("unreadable %s input: %w", event, err)
		}
		in = rec
	}
	if in.Event != "" && in.Event != event {
		return nil, fmt.Errorf("event %s delivered to the %s handler", in.Event, event)
	}
	if in.SessionID == "" {
		return nil, errors.New("hook input has no session_id")
	}
	if e.Now == nil {
		e.Now = time.Now
	}
	if e.Probe != "" {
		return nil, recordProbe(e, event, in)
	}
	f, err := openLedger(e, in.SessionID)
	if err != nil {
		return nil, fmt.Errorf("ledger: %w", err)
	}
	if event == "SessionStart" {
		if err := f.Refresh(time.Second, true); err != nil {
			age, _ := f.Age()
			fmt.Fprintf(os.Stderr, "satelle: stale replica (%s): %v\n", age.Round(time.Millisecond), err)
		}
	}
	h := &handler{Env: e, in: in, f: f}
	h.recordGaps()
	h.bind(event)
	switch event {
	case "SessionStart", "UserPromptSubmit", "Stop", "SessionEnd", "PostToolUse":
		// The session record is load/modify/save; parallel Stop and SessionEnd
		// must not lose each other's update (a cleared Recorded flag).
		unlock, err := h.lockSessions()
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	switch event {
	case "SessionStart":
		return h.sessionStart()
	case "UserPromptSubmit":
		return h.prompt()
	case "PreToolUse":
		return h.preToolUse()
	case "Stop":
		return nil, h.snapshot(false)
	case "SessionEnd":
		return nil, errors.Join(h.finish("session-end"), h.dropTripped())
	case "PostToolUse":
		return nil, h.postToolUse()
	}
	return nil, fmt.Errorf("unknown event %q", event)
}

// HubBudget bounds every hub call one hook run makes, all of them together:
// the shim runs the hook under "timeout -k 1 8" (8 s, Shim), so its hub calls
// (a refresh, a bind, a renewal, a containment hold) end with time left for
// the rest of the hook, and a busy hub's Retry-After is never waited past
// it. What a hook only records (observations) goes to the replica's outbox
// and is sent later; it never waits on the hub for that.
const HubBudget = 6 * time.Second

// openLedger opens the hook's replica with every hub call it sends bounded by
// HubBudget from now.
func openLedger(e Env, session string) (*replica.Store, error) {
	f, err := replica.Open(e.runtime())
	if err != nil {
		return nil, err
	}
	f.Origin = factory.Origin{Host: e.Host, Session: session}
	f.Clock = e.Now
	f.Timeout = time.Second
	f.Deadline = time.Now().Add(HubBudget)
	f.Epoch = e.Launch.Epoch
	f.LeaseItem = e.Launch.Item
	return f, nil
}

type handler struct {
	Env
	in           Input
	f            *replica.Store
	b            Bound
	herdrDone    bool
	herdrSession Herdr
	scratchDone  bool
	scratchDir   string
}

func output(event, context string) ([]byte, error) {
	return json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": event, "additionalContext": context}})
}

// Deny is the only way Claude Code is told to refuse: exit 0 with this JSON,
// never exit 2 (SPEC 9.3). Only an enforce-mode refusal calls it.
func Deny(reason string) []byte {
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}})
	return b
}

// ---- sessions ---------------------------------------------------------

type session struct {
	Harness, Session, Host, Cwd string
	Source                      string
	Start, StartHEAD            string
	LastEvent                   string
	End, EndHEAD                string
	Commits, FilesChanged       int
	Files                       []string
	ContextSent                 bool
	LastStory                   string
	Principal                   string `json:",omitempty"`
	Recorded                    bool
	Gap                         string `json:",omitempty"`
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func (h *handler) sessionPath(id string) string {
	return filepath.Join(h.runtime(), "hook", "sessions", unsafeName.ReplaceAllString(id, "_")+".json")
}

func (h *handler) load(id string) (*session, error) {
	b, err := os.ReadFile(h.sessionPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s session
	return &s, json.Unmarshal(b, &s)
}

func (h *handler) save(s *session) error {
	p := h.sessionPath(s.Session)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(s)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// lockSessions serialises session-record updates across hook processes.
func (h *handler) lockSessions() (func(), error) {
	dir := filepath.Join(h.runtime(), "hook")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "sessions.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := hostfs.Lock(lock); err != nil {
		lock.Close()
		return nil, err
	}
	return func() { lock.Close() }, nil
}

func (h *handler) stamp() string { return h.Now().UTC().Format(time.RFC3339) }

func (h *handler) git(args ...string) string {
	return gitOut(h.Root, args...)
}

// open returns this session's record, creating it (start HEAD) on first sight.
func (h *handler) open() (*session, error) {
	s, err := h.load(h.in.SessionID)
	if err != nil || s != nil {
		return s, err
	}
	s = &session{Harness: "claude", Session: h.in.SessionID, Host: h.Host, Cwd: h.in.Cwd, Source: h.in.Source,
		Start: h.stamp(), StartHEAD: h.git("rev-parse", "HEAD"), LastEvent: h.stamp(), Principal: h.Principal}
	return s, nil
}

// snapshot refreshes the end state: end HEAD, commits since start and files
// changed (committed since start plus uncommitted). Stop fires every turn, so
// this only updates the local record; the ledger record is written once.
func (h *handler) snapshot(final bool) error {
	s, err := h.open()
	if err != nil {
		return err
	}
	s.LastEvent, s.End = h.stamp(), h.stamp()
	s.EndHEAD = h.git("rev-parse", "HEAD")
	files := map[string]bool{}
	if s.StartHEAD != "" && s.EndHEAD != "" {
		fmt.Sscan(h.git("rev-list", "--count", s.StartHEAD+".."+s.EndHEAD), &s.Commits)
		for _, p := range strings.Split(h.git("diff", "--name-only", s.StartHEAD, s.EndHEAD), "\n") {
			if p != "" {
				files[p] = true
			}
		}
	}
	for _, l := range strings.Split(h.git("status", "--porcelain", "--untracked-files=all"), "\n") {
		if len(l) > 3 {
			files[strings.Trim(l[3:], "\"")] = true
		}
	}
	s.Files = []string{}
	for p := range files {
		s.Files = append(s.Files, p)
	}
	sort.Strings(s.Files)
	s.FilesChanged = len(s.Files)
	if len(s.Files) > 100 {
		s.Files = s.Files[:100]
	}
	return h.save(s)
}

// finish writes the one session.seen record. A second call is a no-op, both
// through the local flag and the ledger's once rule.
func (h *handler) finish(how string) error {
	if err := h.snapshot(true); err != nil {
		return err
	}
	s, err := h.load(h.in.SessionID)
	if err != nil || s == nil {
		return err
	}
	return h.record(s, how)
}

func (h *handler) record(s *session, how string) error {
	if s.Recorded {
		return nil
	}
	f := *h.f
	f.Origin = factory.Origin{Host: s.Host, Session: s.Session}
	_, err := f.Observe(factory.OpSessionSeen, s.Session, map[string]any{
		"harness": s.Harness, "session": s.Session, "host": s.Host, "cwd": s.Cwd,
		"start": s.Start, "end": s.End, "start_head": s.StartHEAD, "end_head": s.EndHEAD,
		"commits": s.Commits, "files_changed": s.FilesChanged, "files": s.Files, "ended": how, "gap": s.Gap}, true)
	if err != nil {
		return err
	}
	s.Recorded = true
	return h.save(s)
}

// sweep records sessions that never reported an end (a crashed client, a
// killed terminal), marked as gaps, so each session still appears once.
func (h *handler) sweep() {
	entries, _ := os.ReadDir(filepath.Dir(h.sessionPath("x")))
	for _, en := range entries {
		if !strings.HasSuffix(en.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(filepath.Dir(h.sessionPath("x")), en.Name()))
		var s session
		if err != nil || json.Unmarshal(b, &s) != nil || s.Recorded || s.Session == h.in.SessionID {
			continue
		}
		if last, err := time.Parse(time.RFC3339, s.LastEvent); err == nil && h.Now().Sub(last) > gapAfter {
			s.Gap = "no session end seen"
			if s.End == "" {
				s.End = s.LastEvent
			}
			h.record(&s, "swept")
		}
	}
}

// recordGaps turns lines the shim appended when it could not run the binary,
// and lines runHook appended when the handler failed, into hook.gap events.
// One lock (runtime/hook-gaps.lock) is held across the whole drain, so no two
// drains overlap. The shim appends without a lock, so the live log is still
// claimed by an atomic rename, under a fresh name that exists nowhere (never
// over another file). Under the lock any claim file already present belongs to
// a drain that died (its lock went with it), so it is drained in place, oldest
// first, and the live log last. Nothing is deleted before it is recorded: on
// the first ledger error the unrecorded tail of the current file and every
// unread file are appended back to the live log, and only once that write has
// succeeded are those sources removed.
func (h *handler) recordGaps() {
	dir := h.runtime()
	live := filepath.Join(dir, "hook-gaps.log")
	lock, err := os.OpenFile(filepath.Join(dir, "hook-gaps.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer lock.Close()
	if hostfs.Lock(lock) != nil {
		return
	}
	legacy, _ := filepath.Glob(live + "*.taking") // claims of earlier builds
	dead, _ := filepath.Glob(live + ".*" + claimSuffix)
	sources := append(legacy, dead...)
	sort.Strings(sources)
	if _, err := os.Lstat(live); err == nil {
		if mine, ok := freshClaim(live); ok && os.Rename(live, mine) == nil {
			sources = append(sources, mine)
		}
	}
	for n, p := range sources {
		b, err := os.ReadFile(p)
		if err != nil {
			return // left in place: the next drain retries it
		}
		lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		for i, line := range lines {
			if line == "" {
				continue
			}
			when, what, _ := strings.Cut(line, "\t")
			if _, err := h.f.Observe(factory.OpHookGap, "hook", map[string]string{"at": when, "what": what, "harness": "claude"}, false); err != nil {
				putBack(live, strings.Join(lines[i:], "\n")+"\n", sources[n:])
				return
			}
		}
		os.Remove(p)
	}
}

// claimSuffix names a drain's claim of the live log.
const claimSuffix = ".draining"

// freshClaim returns a claim name no file has; the caller holds the drain lock.
func freshClaim(live string) (string, bool) {
	for i := 0; i < 1000; i++ {
		name := fmt.Sprintf("%s.%d.%d%s", live, os.Getpid(), i, claimSuffix)
		if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
			return name, true
		}
	}
	return "", false
}

// putBack appends tail (the unrecorded rest of files[0]) and the whole of
// files[1:] to the live log, then removes files only if that write succeeded;
// otherwise they stay for the next drain.
func putBack(live, tail string, files []string) {
	rest := tail
	for _, q := range files[1:] {
		more, err := os.ReadFile(q)
		if err != nil {
			return
		}
		rest += string(more)
	}
	f, err := os.OpenFile(live, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, err = f.WriteString(rest)
	if err == nil {
		err = hostfs.Sync(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return
	}
	for _, q := range files {
		os.Remove(q)
	}
}

// AppendGap is how a failing hook run leaves a line for the next run. It is
// best effort: with no runtime directory there is no ledger to record into.
func AppendGap(runtimeDir, event string, cause error) {
	if info, err := os.Stat(runtimeDir); err != nil || !info.IsDir() {
		return
	}
	f, err := os.OpenFile(filepath.Join(runtimeDir, "hook-gaps.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	msg := strings.NewReplacer("\n", " ", "\t", " ").Replace(fmt.Sprintf("%s: %v", event, cause))
	fmt.Fprintf(f, "%s\t%s\n", time.Now().UTC().Format(time.RFC3339), msg)
}

// ---- context ----------------------------------------------------------

type applied struct {
	rev string
	p   *policy.Policy
	err error
}

func (h *handler) policy() applied {
	rev, err := h.Applied()
	if err != nil || rev == "" {
		return applied{err: err}
	}
	p, err := policy.Load(h.control(), rev)
	if err != nil {
		err = &PolicyUnreadable{Revision: rev, Err: err}
	}
	return applied{rev: rev, p: p, err: err}
}

func (h *handler) sessionStart() ([]byte, error) {
	s, err := h.open()
	if err != nil {
		return nil, err
	}
	h.sweep()
	if _, err := h.makeScratch(); err != nil {
		h.gap("the orchestrator scratch directory was not made: " + oneLine(err))
	}
	text := h.context(true)
	pol := h.policy()
	h.policyFault(pol)
	if err := h.exportWithheld(pol); err != nil {
		h.gap("the withheld credentials were not exported: " + oneLine(err))
	}
	if h.herdrSession.Principal != "" {
		if err := h.exportHerdr(h.herdrSession); err != nil {
			h.gap("the orchestrator environment was not exported: " + oneLine(err))
		}
	}
	s.ContextSent, s.LastEvent = true, h.stamp()
	if err := h.save(s); err != nil {
		return nil, err
	}
	return output("SessionStart", text)
}

// prompt re-sends full context only when SessionStart never delivered it; else
// it speaks only when the bound story changed.
func (h *handler) prompt() ([]byte, error) {
	s, err := h.open()
	if err != nil {
		return nil, err
	}
	s.LastEvent = h.stamp()
	story := ""
	if h.b.Item != nil {
		story = h.b.Item.ID
	}
	var text string
	switch {
	case !s.ContextSent:
		text, s.ContextSent = h.context(true), true
	case story != s.LastStory:
		text = h.context(false)
	}
	s.LastStory = story
	if err := h.save(s); err != nil {
		return nil, err
	}
	if text == "" {
		return nil, nil
	}
	return output("UserPromptSubmit", text)
}

// context is the agent-facing text (SPEC 4.1: about 20 lines). full adds what
// Satelle is; the short form is the repository and story state.
func (h *handler) context(full bool) string {
	var b strings.Builder
	line := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	pol := h.policyWithin(h.budget())
	state, _ := h.f.Snapshot()
	name := filepath.Base(h.Root)
	if pol.p != nil && pol.p.Name != "" {
		name = pol.p.Name
	}
	if full {
		switch {
		case pol.p == nil:
			line("Satelle is installed in this repository (%s) with no workflow yet. It is in observe mode: it records what happens and refuses nothing.", name)
		case hookMode(pol.p) == kernel.Enforce:
			line("Satelle governs this repository (%s) under applied policy revision %s, in enforce mode for claude hooks: a file-tool write a check refuses is denied with the rule, the reason and what to do instead (refused events).", name, short(pol.rev))
		default:
			line("Satelle governs this repository (%s) under applied policy revision %s, in observe mode: hooks record what they would refuse (would_refuse events) and refuse nothing yet.", name, short(pol.rev))
		}
		if z, ok := h.herdr(pol, state); ok {
			b.WriteString(z.Brief(h.Getenv(ClaudeEnvFileEnv) != ""))
			line("%s", ScratchAuthority)
		} else if h.Orchestrator.Active() {
			b.WriteString(h.orchestratorBrief(pol))
		}
		if dir := h.scratch(); dir != "" {
			line("%s", ScratchLine(dir))
		}
		if bnd, err := h.boundary(); err == nil {
			line("%s Host setup and work across factories belong to a session started outside every factory.", bnd.Containment().Line())
		}
		if stale := h.staleBinLine(); stale != "" {
			line("%s", stale)
		}
	}
	branch, head := h.git("rev-parse", "--abbrev-ref", "HEAD"), h.git("rev-parse", "--short", "HEAD")
	changed := 0
	for _, l := range strings.Split(h.git("status", "--porcelain"), "\n") {
		if l != "" {
			changed++
		}
	}
	if head == "" {
		line("Repository: not a git work tree, or no commits yet.")
	} else {
		line("Repository: branch %s at %s, %d changed files.", branch, head, changed)
	}
	switch {
	case pol.err != nil:
		line("Policy: revision %s could not be read (%s). Satelle allows everything and records this gap.", short(pol.rev), oneLine(pol.err))
	case pol.p == nil:
		line("Policy: blank install, no applied policy; no workflow, gate or agent is declared.")
	default:
		line("Policy: revision %s, mode %s.", short(pol.rev), hookMode(pol.p))
	}
	if state != nil {
		switch b := h.b; {
		case b.Item != nil && readsCheckout(pol.p, b.Item):
			line("This session is bound to story %s of member %s: %s%s, lease epoch %d until %s, a read-only checkout of main at %s.", b.Item.ID, firstNonEmpty(h.member(state), b.Item.Member, "self"), b.Item.Fields["title"], h.where(pol.p, b.Item),
				b.Item.Lease.Epoch, time.UnixMilli(b.Item.Lease.Until).UTC().Format(time.RFC3339), short(b.Item.Git.Checkout))
			line("satelle attach and satelle done attach and present this station's records, with no revision; the gates run after done, not in this session.")
		case b.Item != nil:
			line("This session is bound to story %s of member %s: %s%s, lease epoch %d until %s, branch %s.", b.Item.ID, firstNonEmpty(h.member(state), b.Item.Member, "self"), b.Item.Fields["title"], h.where(pol.p, b.Item),
				b.Item.Lease.Epoch, time.UnixMilli(b.Item.Lease.Until).UTC().Format(time.RFC3339), b.Item.Git.Branch)
			line("satelle commit, satelle push and satelle done commit, push and present this story; the gates run after done, not in this session.")
		case b.Mismatch != "":
			line("%s; this session is not bound to it, so its writes here are outside any lease.", strings.ToUpper(b.Mismatch[:1])+b.Mismatch[1:])
		case b.Other != "":
			line("This worktree's lease (story %s) is bound to another session (%s), so this session's writes here are outside its lease.", b.Leased, b.Other)
		case b.Lapsed:
			line("The lease on this worktree (story %s) has lapsed or been fenced, so this session holds no lease until the story is claimed again.", b.Leased)
		default:
			line("This session is bound to no story: no live lease covers this checkout (satelle open ITEM starts one in a story worktree).")
			if z, ok := h.herdr(pol, state); ok {
				h.Principal = z.Principal
			}
			line("%s", h.principalLine(state))
		}
	}
	if full {
		principles := ""
		if pol.p != nil {
			principles = kernel.KernelPrinciplesPrompt()
		}
		if h.orchestrating() {
			b.WriteString(h.waiting(pol, state, b.Len()+len(principles)))
		}
		b.WriteString(h.constitution(pol, state, b.Len()+len(principles)))
		b.WriteString(principles)
	}
	return b.String()
}

func (h *handler) orchestratorBrief(pol applied) string {
	if pol.p == nil {
		return h.Orchestrator.Context() + "\n"
	}
	text := OrchestratorBrief(pol.p, h.control(), h.Orchestrator.Harness)
	if from := h.Orchestrator.Revision; from != "" && !sameRevision(from, pol.rev) {
		text += fmt.Sprintf("\nThis session was started with the orchestrator settings of revision %s; the policy has since been applied at revision %s, whose role and rules are the ones above. The harness's own permission rules stay those of revision %s until the orchestrator is started again with satelle orchestrate.\n", short(from), short(pol.rev), short(from))
	}
	return text
}

func sameRevision(a, b string) bool {
	return a != "" && b != "" && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

func (h *handler) waiting(pol applied, state *factory.State, used int) string {
	if state == nil {
		return ""
	}
	stories := WaitingStories(state)
	limit, budget := 0, -1
	if pol.p != nil {
		limit = pol.p.Hooks["claude"].ContextLimitBytes
	}
	if limit > 0 {
		budget = limit - used
		if pol.err == nil && pol.p != nil {
			if text := pol.p.ConstitutionPrompt(h.member(state)); text != "" {
				budget -= 1 + len(text)
			}
		}
	}
	seq, _ := state.Head()
	text, cut := WaitingSection(stories, fmt.Sprintf("event %d, %s", seq, h.stamp()), budget)
	if cut > 0 {
		h.gap(fmt.Sprintf("orchestrator story list cut: %d of %d stories not listed, above the claude context limit of %d bytes", cut, len(stories), limit))
	}
	return text
}

func readsCheckout(p *policy.Policy, it *factory.Item) bool {
	if p == nil || it.Git == nil {
		return false
	}
	st, ok := p.Workflows[it.Workflow].Stations[it.Station]
	return ok && st.PresentsRecords()
}

func (h *handler) principalLine(state *factory.State) string {
	held := h.holdsPrincipal(state, h.Principal)
	if z := h.herdrSession; z.Principal != "" && z.Principal == h.Principal {
		held = z.Authoriser == ""
	}
	if person := h.authoriser(state, h.Principal, held); person != "" {
		return AuthorisedOrchestratorLine(person)
	}
	p, declared := state.Authority[h.Principal]
	switch {
	case h.Principal == "":
		return "No agent principal is declared for this session (SATELLE_PRINCIPAL): guarded commands are refused here, never run as the host's person; satelle help commands names each one's least role."
	case !declared || p.Person:
		return fmt.Sprintf("SATELLE_PRINCIPAL names %q, which is not a declared agent principal: guarded commands are refused here until a person declares it from their own terminal (satelle principal add %s --kind agent --roles orchestrator; an agent session cannot).", h.Principal, h.Principal)
	}
	return fmt.Sprintf("Outside a lease this session acts as agent principal %s (roles %s): the ledger records its commands as %s.", h.Principal, strings.Join(p.Roles, ", "), h.Principal)
}

const constitutionBudget = 3 * time.Second

func (h *handler) budget() time.Duration {
	if h.Budget > 0 {
		return h.Budget
	}
	return constitutionBudget
}

func (h *handler) policyWithin(budget time.Duration) applied {
	done := make(chan applied, 1)
	go func() { done <- h.policy() }()
	select {
	case pol := <-done:
		return pol
	case <-time.After(budget):
		return applied{err: fmt.Errorf("the applied policy was not read within the hook's budget of %s", budget)}
	}
}

func (h *handler) member(state *factory.State) string {
	if h.Member != "" {
		return h.Member
	}
	if lf, ok := worktree.Covering(h.runtime(), h.Root); ok && lf.Member != "" {
		return lf.Member
	}
	if state == nil {
		return ""
	}
	item := h.Item
	if item == "" {
		item = h.b.Leased
	}
	if it := state.Items[item]; it != nil {
		return it.Member
	}
	return ""
}

func (h *handler) constitution(pol applied, state *factory.State, used int) string {
	if pol.err != nil {
		reason := oneLine(pol.err)
		h.gap("constitution not read: " + reason)
		return fmt.Sprintf("Constitution: could not be read at the applied policy (%s); this session goes without it until it is read again (satelle constitution prints it).\n", reason)
	}
	if pol.p == nil {
		return ""
	}
	member := h.member(state)
	text := pol.p.ConstitutionPrompt(member)
	if text == "" {
		return ""
	}
	limit := pol.p.Hooks["claude"].ContextLimitBytes
	if limit <= 0 || used+1+len(text) <= limit {
		return "\n" + text
	}
	var files []string
	for _, c := range pol.p.Composed(member) {
		files = append(files, c.File)
	}
	command := "satelle constitution"
	if kernel.ConstitutionPath(member) != kernel.FactoryConstitution {
		command += " --member " + member
	}
	h.gap(fmt.Sprintf("constitution index: Satelle's lines and the constitution are %d bytes, above the claude context limit of %d bytes", used+1+len(text), limit))
	return fmt.Sprintf("\nConstitution: %s at the applied policy %s, not inlined because with Satelle's lines it is %d bytes, above the %d byte context limit declared for claude hooks ([hooks.claude] context_limit_bytes); %s prints it.\n",
		strings.Join(files, " then "), short(pol.rev), used+1+len(text), limit, command)
}

func oneLine(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}

func (h *handler) gap(what string) {
	if _, err := h.f.Observe(factory.OpHookGap, "hook", map[string]string{"at": h.stamp(), "what": what, "harness": "claude"}, false); err != nil {
		AppendGap(h.runtime(), h.in.Event, fmt.Errorf("%s (not recorded: %v)", what, err))
	}
}

func (h *handler) where(p *policy.Policy, it *factory.Item) string {
	if p == nil || it.Workflow == "" {
		return ""
	}
	if it.Station == "" {
		return fmt.Sprintf(" (workflow %s, not yet placed at a station)", it.Workflow)
	}
	st := p.Workflows[it.Workflow].Stations[it.Station]
	return fmt.Sprintf(" (workflow %s, station %s, commands: %s)", it.Workflow, it.Station, strings.Join(st.Commands, ", "))
}

// ---- PreToolUse -------------------------------------------------------

// Refusal is what enforce mode refuses and observe mode records: the rule,
// why, the path, and what to do instead (SPEC 9.5).
type Refusal struct{ Rule, Reason, Path, Instead string }

// Text is the refusal as the agent reads it in enforce mode.
func (r Refusal) Text() string {
	return fmt.Sprintf("Satelle refused this write (rule %s): %s. Why: %s Instead: %s", r.Rule, r.Path, r.Reason, r.Instead)
}

// hookMode is the claude hooks' mode under an applied policy: [hooks.claude]
// mode over the top-level mode, the most specific winning (SPEC 10.1).
func hookMode(p *policy.Policy) kernel.Mode {
	if p == nil {
		return kernel.Observe
	}
	return kernel.EffectiveMode(p.Mode, p.Hooks["claude"].Mode)
}

var shellTools = map[string]bool{"Bash": true, "REPL": true}

var fileWriteTools = map[string]bool{"Write": true, "Edit": true, "MultiEdit": true, "NotebookEdit": true}

func (h *handler) preToolUse() ([]byte, error) {
	if shellTools[h.in.ToolName] {
		if out, refused := h.guardPublish(); refused {
			return out, nil
		}
		if out, refused, err := h.guardOwned(); refused || err != nil {
			return out, err
		}
		if err := h.recordListing(); err != nil {
			return nil, err
		}
		if err := h.recordRuntimeListing(); err != nil {
			return nil, err
		}
		return h.herdrAllow()
	}
	if readTools[h.in.ToolName] {
		if out, handled, err := h.readOtherSession(); handled || err != nil {
			return out, err
		}
		return h.readOutsideSession()
	}
	if !fileWriteTools[h.in.ToolName] {
		return nil, nil
	}
	var ti toolInput
	if err := json.Unmarshal(h.in.ToolInput, &ti); err != nil {
		return nil, err
	}
	if out, refused, err := h.outsideBoundary(firstNonEmpty(ti.FilePath, ti.NotebookPath)); refused || err != nil {
		return out, err
	}
	if out, handled, err := h.outsideScratch(firstNonEmpty(ti.FilePath, ti.NotebookPath)); handled || err != nil {
		return out, err
	}
	if h.Member != "" {
		return nil, nil
	}
	pol := h.policy()
	if pol.p == nil {
		return nil, pol.err
	}
	var checks []string
	r := decide(h.Root, h.in.Cwd, firstNonEmpty(ti.FilePath, ti.NotebookPath), h.b, pol.p, func(rule string) { checks = append(checks, rule) })
	subject := h.in.SessionID
	switch {
	case h.b.Item != nil:
		subject = h.b.Item.ID
	case h.b.Leased != "":
		subject = h.b.Leased
	}
	if r == nil {
		if len(checks) == 0 {
			return nil, nil
		}
		run := map[string]any{"harness": "claude", "checks": checks, "policy": pol.rev}
		if h.b.Item != nil {
			run["epoch"] = h.b.Item.Lease.Epoch // the observation log line names it
		}
		_, err := h.f.Observe(factory.OpHookRun, subject, run, false)
		return nil, err
	}
	mode, escaped := h.mode(pol.p, subject)
	evidence := map[string]any{
		"checks":  checks,
		"harness": "claude", "tool": h.in.ToolName, "path": r.Path, "rule": r.Rule, "reason": r.Reason, "instead": r.Instead,
		"policy": pol.rev, "mode": string(mode), "sees": "file path, not bytes"}
	if escaped {
		evidence["escaped"] = true
	}
	if h.b.Item != nil {
		evidence["epoch"] = h.b.Item.Lease.Epoch
	}
	op := factory.OpWouldRefuse
	if mode == kernel.Enforce {
		op = factory.OpRefused
	}
	// The record comes first: a refusal the ledger cannot hold is a gap, and
	// a hook never blocks by failing (SPEC 9.3), so the caller then allows.
	if _, err := h.f.Observe(op, subject, evidence, false); err != nil {
		return nil, err
	}
	if mode == kernel.Enforce {
		return Deny(r.Text()), nil
	}
	return nil, nil
}

func (h *handler) outsideBoundary(target string) ([]byte, bool, error) {
	if target == "" {
		return nil, false, nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(h.in.Cwd, target)
	}
	b, err := h.boundary()
	if err != nil {
		return nil, false, err
	}
	target = resolveExisting(target)
	if b.Contains(target) {
		return nil, false, nil
	}
	r := b.refusal(target)
	subject := h.in.SessionID
	switch {
	case h.b.Item != nil:
		subject = h.b.Item.ID
	case h.b.Leased != "":
		subject = h.b.Leased
	}
	evidence := map[string]any{
		"checks": []string{RuleOutsideFactory}, "harness": "claude", "tool": h.in.ToolName, "path": r.Path, "rule": r.Rule,
		"reason": r.Reason, "instead": r.Instead, "boundary": b.Roots(), "mode": "every", "sees": "file path, not bytes"}
	if rev, err := h.Applied(); err == nil && rev != "" {
		evidence["policy"] = rev
	}
	if h.b.Item != nil {
		evidence["epoch"] = h.b.Item.Lease.Epoch
	}
	if _, err := h.f.Observe(factory.OpRefused, subject, evidence, false); err != nil {
		fmt.Fprintf(os.Stderr, "satelle: the refusal could not be recorded: %v\n", err)
	}
	return Deny(r.Text()), true, nil
}

// mode is the mode a refusal on subject runs in: the applied policy's claude
// hook mode, except that a person's live escape covering subject (or all)
// turns enforce into observe for its window (SPEC 10.3); escaped says so.
func (h *handler) mode(p *policy.Policy, subject string) (m kernel.Mode, escaped bool) {
	if m = hookMode(p); m != kernel.Enforce {
		return m, false
	}
	state, err := h.f.Snapshot()
	if err != nil {
		return m, false
	}
	item := subject
	if h.b.Item != nil {
		item = h.b.Item.ID
	}
	if state.Escaped(item, h.Now()) {
		return kernel.Observe, true
	}
	return m, false
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// Bound is a session's standing in its checkout, from the ledger and the
// lease files (SPEC 8.2): bound to the live lease of the worktree it works in,
// or not.
type Bound struct {
	// Item is the story whose live lease this session is bound to.
	Item *factory.Item
	// Leased names the story whose lease file covers the checkout ("" none).
	Leased string
	// Other is the session the checkout's live lease is bound to instead.
	Other string
	// Lapsed is set when the checkout's lease is no longer live (expired or
	// fenced by a later epoch).
	Lapsed bool
	// Mismatch explains why a launched session's identity is not the lease
	// of the worktree it runs in (an old child after a reopen, or a child
	// working in another story's worktree).
	Mismatch string
}

// Decide is the file-tool refusal rule set of SPEC 9.1, in order: outside
// the session's checkout, into Satelle's own files, then by lease: a write
// from a session other than the one bound to the worktree's lease
// (unbound-session), a write no live lease covers (no-lease), and a bound
// session's write outside its station's scope (outside-scope).
// A nil result means no rule would refuse.
func Decide(root, cwd, target string, b Bound, p *policy.Policy) *Refusal {
	return decide(root, cwd, target, b, p, func(string) {})
}

func decide(root, cwd, target string, b Bound, p *policy.Policy, checked func(string)) *Refusal {
	if target == "" {
		return nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(cwd, target)
	}
	checked("outside-checkout")
	target = resolveExisting(target)
	rel, err := filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(rel) {
		return &Refusal{"outside-checkout", "The write is outside this repository's checkout; a session writes only inside the checkout it is bound to.", target,
			"write inside this checkout; work on another repository through a story of its own (satelle open ITEM there)."}
	}
	checked("protected-path")
	rel = filepath.ToSlash(rel)
	switch first, _, _ := strings.Cut(rel, "/"); {
	case first == ".git" || rel == ".satelle/runtime" || strings.HasPrefix(rel, ".satelle/runtime/"):
		return &Refusal{"protected-path", "Satelle's ledger and runtime and git metadata change only through Satelle and git commands, never file tools.", rel,
			"use the satelle CLI (satelle commit, satelle push, satelle done) or git."}
	case first == ".satelle" && !processWrite(b, p, rel):
		return &Refusal{"protected-path", "Satelle's process files change only through governed items and Satelle commands, not file tools.", rel,
			"change process files in a process story whose station scope covers them (satelle open ITEM), or use the satelle CLI."}
	case rel == ".claude/settings.json":
		return &Refusal{"protected-path", "The harness wiring is generated from the applied policy.", rel,
			"change the policy through a process story; policy apply regenerates the wiring (satelle install --harness claude)."}
	}
	switch {
	case b.Item == nil && b.Mismatch != "":
		return &Refusal{"no-lease", b.Mismatch + "; this session neither binds to nor renews that lease, so it does not write here.", rel,
			"work in the worktree of the story this session was launched for, or open this one with satelle open ITEM."}
	case b.Item == nil && b.Other != "":
		return &Refusal{"unbound-session", fmt.Sprintf("This worktree's lease (story %s) is bound to another session (%s); only that session writes here.", b.Leased, b.Other), rel,
			"leave this worktree to its session; open a story lease of your own with satelle open ITEM."}
	case b.Item == nil && b.Lapsed:
		return &Refusal{"no-lease", fmt.Sprintf("The lease on this worktree (story %s) has lapsed or was fenced.", b.Leased), rel,
			fmt.Sprintf("claim the story again with satelle open %s before writing.", b.Leased)}
	case b.Item == nil:
		return &Refusal{"no-lease", "No live lease covers this checkout; file-tool writes belong in a leased story worktree.", rel,
			"open a story lease with satelle open ITEM and write in its worktree."}
	}
	bound := b.Item
	if st, ok := p.Workflows[bound.Workflow].Stations[bound.Station]; ok && bound.Station != "" && st.PresentsRecords() {
		checked(RuleReadOnlyCheckout)
		return &Refusal{RuleReadOnlyCheckout, fmt.Sprintf("Station %s reads a checkout of the member's main and writes no file: its work is the records it attaches.", bound.Station), rel,
			"keep the checkout as it is; attach what this station produces with satelle attach NAME --file - (standard input), then satelle done."}
	}
	if st, ok := p.Workflows[bound.Workflow].Stations[bound.Station]; ok && bound.Station != "" {
		checked("outside-scope")
		if why := st.Scope.Outside(bound.Station, rel); why != "" {
			return &Refusal{"outside-scope", why, rel,
				"write only inside the station's scope (satelle validate --plan shows it); if the story needs this path, raise it with satelle ask or record it with satelle fault."}
		}
	}
	return nil
}

// processWrite reports whether a write to the process files (.satelle/, not
// its runtime) is a process story's own work: the session is bound to an
// item of a workflow with an apply station (the substrate's, SPEC 13) whose
// station scope declares a write glob covering the path and denies none.
// Every other session's write there is refused (SPEC 9.1).
func processWrite(b Bound, p *policy.Policy, rel string) bool {
	if b.Item == nil || p == nil || b.Item.Station == "" {
		return false
	}
	flow, ok := p.Workflows[b.Item.Workflow]
	if !ok || factory.SubstrateWorkflow(map[string]kernel.Flow{b.Item.Workflow: flow}) == "" {
		return false
	}
	st, ok := flow.Stations[b.Item.Station]
	return ok && len(st.Scope.Write) != 0 && st.Scope.Outside(b.Item.Station, rel) == ""
}

// resolveExisting resolves p one component at a time, as the OS would:
// each existing component's links are resolved before the next is applied,
// and ".." steps up from the physical directory reached so far, never
// lexically. So sub/link/../secret.txt, with link pointing outside the
// checkout, lands outside it, and a link inside the checkout that points
// outside it is seen for what it is. Components below one that does not exist
// cannot be links and are joined as written.
func resolveExisting(p string) string {
	vol := filepath.VolumeName(p)
	cur := vol + string(filepath.Separator)
	if phys, err := filepath.EvalSymlinks(cur); err == nil {
		cur = phys
	}
	exists := true
	for _, part := range strings.FieldsFunc(p[len(vol):], func(r rune) bool { return os.IsPathSeparator(uint8(r)) }) {
		switch part {
		case ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			if !exists {
				_, err := os.Lstat(cur)
				exists = err == nil
			}
			continue
		}
		next := filepath.Join(cur, part)
		if exists {
			if phys, err := filepath.EvalSymlinks(next); err == nil {
				cur = phys
				continue
			}
			exists = false
		}
		cur = next
	}
	return cur
}

// recordProbe writes the session a probe's hook saw, for doctor --agents
// --live to read; nothing is bound or recorded in the ledger.
func recordProbe(e Env, event string, in Input) error {
	if !agentcheck.ValidNonce(e.Probe) {
		return fmt.Errorf("unusable %s %q", agentcheck.ProbeEnv, e.Probe)
	}
	path := agentcheck.ProbePath(e.runtime(), e.Probe)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(agentcheck.ProbeRecord{Nonce: e.Probe, Harness: "claude", Session: in.SessionID, Event: event,
		Cwd: in.Cwd, At: e.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	return writeFile(path, b)
}
