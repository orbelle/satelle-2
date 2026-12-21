package driver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// The session's context, which is also its initial prompt (SPEC 8.2): the
// constitution, the kernel's principles, then the principles the skill names, the skill, the item (title,
// intent, acceptance), scope and commands, findings from the last failed
// presentation, and the agent commands. Its situation selects what is
// repeated: fresh (first visit), rework (returned with findings) or resume
// (re-dispatched after a lapse, with the previous session's log tail).

// Situations.
const (
	Fresh   = "fresh"
	Rework  = "rework"
	Resume  = "resume"
	Reprint = "printed again by satelle context"
)

// Brief is what a session's context is built from.
type Brief struct {
	Factory string
	Policy  *policy.Policy
	Control string // the control repository, read at Policy.Revision
	Item    *factory.Item
	Station string
	// Risk is the effective risk the station is dispatched at (SPEC 22.3),
	// rendered in place of the station's own; empty renders the station's.
	Risk      string
	Worktree  string
	Situation string
	// Findings are the failed obligations of the last return (rework).
	Findings []Failure
	// LogTail is the end of the previous session's log (resume).
	LogTail      string
	Interactive  bool
	Orphans      []Orphan
	Retries      []factory.Retried
	Records      []factory.RecordBody
	Round        int
	LeaseSeconds int
}

type Orphan struct {
	Epoch    uint64 `json:"-"`
	Branch   string `json:"branch"`
	Revision string `json:"revision"`
}

func orphansOf(s *factory.State, id string) []Orphan {
	var out []Orphan
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id {
			continue
		}
		if e.Operation == factory.OpAdvance || e.Operation == factory.OpReturn {
			break
		}
		var o Orphan
		if e.Operation == "lease.orphan" && json.Unmarshal([]byte(e.Evidence), &o) == nil && o.Branch != "" {
			o.Epoch = e.Epoch
			out = append(out, o)
		}
	}
	slices.Reverse(out)
	return out
}

// Failure is one failed obligation of a return: the gate, its findings and
// the tail of its output.
type Failure struct {
	Gate     string            `json:"gate"`
	Findings []factory.Finding `json:"findings"`
	Output   string            `json:"output"` // blob digest
	Tail     string            `json:"-"`
}

func lastReturn(s *factory.State, f interface {
	Blob(sum string) ([]byte, error)
}, id string) []Failure {
	return returned(s, f.Blob, id)
}

func returned(s *factory.State, blob func(string) ([]byte, error), id string) []Failure {
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id {
			continue
		}
		switch e.Operation {
		case factory.OpAdvance, factory.OpHold:
			return nil
		case factory.OpReturn:
			var ev struct{ Failed []Failure }
			if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
				return nil
			}
			for i := range ev.Failed {
				if blob == nil {
					continue
				}
				if out, err := blob(ev.Failed[i].Output); err == nil {
					ev.Failed[i].Tail = tail(string(out), 30, 2048)
				}
			}
			return ev.Failed
		}
	}
	return nil
}

// tail is the last n lines of text, at most max bytes.
func tail(text string, n, max int) string {
	text = strings.TrimRight(text, "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > max {
		out = "…" + out[len(out)-max:]
	}
	return out
}

func logTail(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return ""
	}
	return tail(string(b), 40, 4096)
}

// skill reads a skill at the policy revision (skills/NAME.md or
// skills/NAME/SKILL.md) and the principles its front matter names.
func (b Brief) skill(name string) (body string, principles []string) {
	if name == "" || b.Policy == nil {
		return "", nil
	}
	data, err := policy.Show(b.Control, b.Policy.Revision, "skills/"+name+".md")
	if err != nil {
		if data, err = policy.Show(b.Control, b.Policy.Revision, "skills/"+name+"/SKILL.md"); err != nil {
			return "", nil
		}
	}
	return kernel.SkillText(string(data))
}

func (b Brief) file(name string) string {
	if b.Policy == nil {
		return ""
	}
	data, err := policy.Show(b.Control, b.Policy.Revision, name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

type section struct{ heading, text string }

// sections are the story's sections in its kind's shape order (substrate:
// kinds/<kind>.toml), then any other section field by name. The criteria
// section is given as its numbered criteria, AC1, AC2, ..., as the ledger
// addresses them.
func (b Brief) sections() []section {
	it := b.Item
	shape := b.Policy.Shapes[it.Kind]
	criteria := kernel.SectionField(shape.Criteria)
	var out []section
	seen := map[string]bool{}
	for _, f := range kernel.ReservedFields {
		seen[f] = true
	}
	add := func(heading, field string) {
		if seen[field] {
			return
		}
		seen[field] = true
		text := strings.TrimSpace(it.Fields[field])
		if field == criteria && len(it.Criteria) > 0 {
			var list []string
			for _, c := range it.Criteria {
				list = append(list, fmt.Sprintf("- %s: %s", c.ID, c.Text))
			}
			text = "Acceptance criteria, each to be met and addressed by its ID:\n" + strings.Join(list, "\n")
		}
		if text != "" {
			out = append(out, section{heading, text})
		}
	}
	for _, sec := range shape.Sections {
		add(sec.Heading, kernel.SectionField(sec.Heading))
	}
	if shape.Criteria != "" {
		add(shape.Criteria, criteria)
	}
	for _, field := range slices.Sorted(maps.Keys(it.Fields)) {
		add(headingOf(field), field)
	}
	if len(out) == 0 && strings.TrimSpace(it.Fields["body"]) != "" {
		out = append(out, section{"Story", strings.TrimSpace(it.Fields["body"])})
	}
	if criteria == "" && len(it.Criteria) > 0 {
		var list []string
		for _, c := range it.Criteria {
			list = append(list, fmt.Sprintf("- %s: %s", c.ID, c.Text))
		}
		out = append(out, section{"Acceptance criteria", strings.Join(list, "\n")})
	}
	return out
}

// headingOf turns a section field back into a heading: intent is Intent.
func headingOf(field string) string {
	h := strings.ReplaceAll(field, "-", " ")
	if h == "" {
		return h
	}
	return strings.ToUpper(h[:1]) + h[1:]
}

func (b Brief) Prompt() string {
	prompt, _ := b.Compose()
	return prompt
}

func (b Brief) Compose() (string, kernel.Start) {
	var w bytes.Buffer
	var start kernel.Start
	line := func(f string, a ...any) { fmt.Fprintf(&w, f+"\n", a...) }
	from := 0
	begin := func() { from = w.Len() }
	end := func(part string) { start.Add(part, w.Len()-from) }
	it := b.Item
	flow := b.Policy.Workflows[it.Workflow]
	st := flow.Stations[b.Station]
	line("# Satelle: story %s at station %s", it.ID, b.Station)
	line("")
	line("You are an agent working one story in factory %s, under applied policy %s. Situation: %s.", b.Factory, short(b.Policy.Revision), b.Situation)
	if b.Interactive {
		line("A person opened this session with satelle open and steers it. Do the station's work, then present it.")
	} else {
		line("Satelle launched this session: no person is driving it and none will answer questions here. Do the station's work, then present it.")
	}
	// The factory's constitution, then the item's member's, from the applied
	// policy (SPEC 22.2 decision 4): the same section every judge and
	// approver prompt carries.
	begin()
	if c := b.Policy.ConstitutionPrompt(it.Member); c != "" {
		line("")
		w.WriteString(c)
	}
	end(kernel.PartConstitution)
	skill, principles := b.skill(st.Skill)
	begin()
	w.WriteString(kernel.KernelPrinciplesPrompt())
	for _, name := range principles {
		if text := b.file("principles/" + name + ".md"); text != "" {
			line("")
			line("## Principle: %s", name)
			line("")
			line("%s", text)
		}
	}
	end(kernel.PartPrinciples)
	begin()
	if skill != "" {
		line("")
		line("## Skill: %s", st.Skill)
		line("")
		line("%s", skill)
	}
	end(kernel.PartSkill)
	begin()
	line("")
	line("## Story %s: %s", it.ID, it.Fields["title"])
	if len(it.Tags) > 0 || it.Category != "" {
		line("")
		line("Category: %s. Tags: %s.", cmpOr(it.Category, "none"), cmpOr(strings.Join(it.Tags, ", "), "none"))
	}
	for _, sec := range b.sections() {
		line("")
		line("### %s", sec.heading)
		line("")
		line("%s", sec.text)
	}
	end(kernel.PartStory)
	begin()
	for _, r := range b.Records {
		line("")
		line("## Record %s (sha256 %s, station %s, round %d)", r.Name, r.SHA256, r.Station, r.Round)
		line("")
		line("%s", strings.TrimRight(string(r.Body), "\n"))
	}
	end(kernel.PartRecords)
	line("")
	line("## Station %s (workflow %s)", b.Station, it.Workflow)
	line("")
	if st.Task != "" {
		line("- Task: %s, risk %s.", st.Task, cmp.Or(b.Risk, st.Risk, "low"))
	}
	if st.PresentsRecords() {
		line("- Checkout: %s, the member's main at a recorded revision, read only: this station writes no file and creates no branch.", b.Worktree)
		if len(st.Outputs) > 0 {
			line("- Records this station requires: %s.", strings.Join(st.Outputs, ", "))
		}
	} else {
		line("- Worktree: %s on branch story/%s (only this branch is yours).", b.Worktree, it.ID)
	}
	if b.Round > 0 {
		line("- Meter: station %s, round %d (the %s session at this station), lease %s, renewed while the session runs.", b.Station, b.Round, ordinal(b.Round), leaseLength(b.LeaseSeconds))
		line("  \"$SATELLE_BIN\" lease check prints the time elapsed, the lease time left and the round.")
	}
	if len(st.Scope.Write) > 0 {
		line("- Scope: you may write %s.", strings.Join(quote(st.Scope.Write), ", "))
	}
	if len(st.Scope.Deny) > 0 {
		line("- Never write %s.", strings.Join(quote(st.Scope.Deny), ", "))
	}
	if len(st.Commands) > 0 {
		commands := b.Policy.Members[it.Member].Commands
		line("- Commands you may run (advisory: the gates run them again on your pushed revision):")
		for _, name := range st.Commands {
			line("  - %s: %s", name, commands[name])
		}
	}
	if len(st.Gates) > 0 {
		what := "the pushed revision"
		if st.PresentsRecords() {
			what = "the attached records"
		}
		line("- After you present, the driver runs the gates %s on %s.", strings.Join(st.Gates, ", "), what)
	}
	begin()
	if len(b.Findings) > 0 {
		line("")
		line("## Findings from the last failed presentation (rework)")
		line("")
		line("Your last presentation was returned. Fix these, then present again:")
		for _, f := range b.Findings {
			for _, fd := range f.Findings {
				where := ""
				if fd.Location != "" {
					where = " (" + fd.Location + ")"
				}
				if len(fd.Criteria) > 0 {
					where += " [" + strings.Join(fd.Criteria, ",") + "]"
				}
				first, rest, lines := strings.Cut(fd.Text, "\n")
				line("- %s: %s%s: %s", f.Gate, fd.ID, where, first)
				if lines {
					line("")
					line("```")
					line("%s", rest)
					line("```")
				}
			}
			if len(f.Findings) == 0 {
				line("- %s failed", f.Gate)
			}
			if f.Tail != "" {
				line("")
				line("Output of %s (end):", f.Gate)
				line("")
				line("```")
				line("%s", f.Tail)
				line("```")
			}
		}
	}
	end(kernel.PartFindings)
	begin()
	if len(b.Retries) > 0 {
		line("")
		line("## Offered again after hosts returned it")
		line("")
		line("Hosts returned this story at %s with satelle done --cannot, and it was offered to every host again once the cause was fixed:", b.Station)
		for _, r := range b.Retries {
			var hosts []string
			for _, c := range r.Cleared {
				hosts = append(hosts, fmt.Sprintf("host %s: %s", c.Host, c.Reason))
			}
			line("- %s by %s: %s (returns cleared: %s)", cmpOr(r.At, "-"), cmpOr(r.Person, "-"), r.Why, strings.Join(hosts, "; "))
		}
	}
	if b.Situation == Resume {
		line("")
		line("## Resume")
		line("")
		line("An earlier session at this station ended without presenting (its lease lapsed or it exited). Continue from what the branch holds.")
		if b.LogTail != "" {
			line("Its log ended with:")
			line("")
			line("```")
			line("%s", b.LogTail)
			line("```")
		}
	}
	if len(b.Orphans) > 0 {
		line("")
		line("## Unpushed commits kept from earlier sessions")
		line("")
		line("These sessions ended with commits they never pushed. Each is kept on a local branch of the member's checkout; inspect it and carry over what still serves the story:")
		for _, o := range b.Orphans {
			line("- %s at %s (epoch %d)", o.Branch, short(o.Revision), o.Epoch)
		}
	}
	end(kernel.PartResume)
	line("")
	line("## How to finish")
	line("")
	if st.PresentsRecords() {
		line("1. Read the checkout; write nothing in it (a write there is refused, rule read-only-checkout).")
		line("2. \"$SATELLE_BIN\" attach NAME --file F for each record (F outside the checkout, or - for standard input).")
		line("3. \"$SATELLE_BIN\" done (presents the attached records, no revision, and returns at once; the gates run after it, not in this session). Then end the session.")
		line("$SATELLE_BIN is the satelle that drives this session (also first on PATH); another satelle on the host may be a different version.")
		line(CannotLine)
		line("Do not commit, push, merge or open pull requests. If Satelle itself is in the way, say so in your last message and end without done.")
	} else {
		line("1. Make the change in the worktree and stage it with git add.")
		line("2. \"$SATELLE_BIN\" commit -m MESSAGE (checks the staged paths against the scope, then commits on story/%s).", it.ID)
		line("3. \"$SATELLE_BIN\" push (pushes story/%s, and only it).", it.ID)
		line("4. \"$SATELLE_BIN\" done (presents the pushed HEAD and returns at once; the gates run after it, not in this session). Then end the session.")
		line("$SATELLE_BIN is the satelle that drives this session (also first on PATH); another satelle on the host may be a different version.")
		line(CannotLine)
		line("Do not push any other branch, merge, or open pull requests; never push main. If Satelle itself is in the way, say so in your last message and end without done.")
	}
	out := w.String()
	start.Finish(len(out))
	return out, start
}

const CannotLine = "If this host cannot do the story's work (a program, credential or access it lacks), end the session with \"$SATELLE_BIN\" done --cannot REASON: the story goes back to its station's queue with the reason, and this host is not offered it there again."

func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

func leaseLength(seconds int) string {
	return (time.Duration(cmp.Or(seconds, factory.LeaseSeconds)) * time.Second).String()
}

func quote(globs []string) []string {
	out := slices.Clone(globs)
	for i, g := range out {
		out[i] = "\"" + g + "\""
	}
	return out
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

// situation is fresh, rework or resume for an item about to be dispatched:
// resume after any session at the station ended without presenting, an
// unavailable one included (its worktree is kept).
func situation(s *factory.State, id string, failures []Failure) string {
	switch {
	case s.Interrupted(id):
		return Resume
	case len(failures) > 0:
		return Rework
	}
	return Fresh
}
