package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

const showUsage = "usage: satelle show ITEM [--json] | satelle show ITEM --log EPOCH [--raw]"

func showCommand(args []string, g globals) error {
	var id, epochArg string
	asJSON, raw, wantLog := false, false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--json" || a == "-json":
			asJSON = true
		case a == "--raw" || a == "-raw":
			raw = true
		case a == "--log" || a == "-log":
			if wantLog || i+1 >= len(args) {
				return errors.New(showUsage)
			}
			wantLog, epochArg = true, args[i+1]
			i++
		case strings.HasPrefix(a, "-") || id != "":
			return errors.New(showUsage)
		default:
			id = a
		}
	}
	if id == "" || raw && !wantLog || wantLog && asJSON {
		return errors.New(showUsage)
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	r, err := openReader(dir)
	if err != nil {
		return err
	}
	s, err := r.Snapshot()
	if err != nil {
		return err
	}
	local := &factory.Factory{Dir: dir}
	if wantLog {
		return showLog(os.Stdout, s, id, epochArg, raw, func(sum string) ([]byte, error) {
			if data, err := local.Blob(sum); err == nil {
				return data, nil
			}
			return r.Blob(sum)
		})
	}
	v, err := buildShow(s, id, time.Now(), local.Blob)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(v)
	}
	writeShow(os.Stdout, v)
	return nil
}

func showLog(w io.Writer, s *factory.State, id, epochArg string, raw bool, blob func(string) ([]byte, error)) error {
	if s.Items[id] == nil {
		return fmt.Errorf("no item %q", id)
	}
	epoch, err := strconv.ParseUint(epochArg, 10, 64)
	if err != nil || epoch == 0 {
		return fmt.Errorf("--log takes an epoch, a positive whole number: %q", epochArg)
	}
	l, ok := s.SessionLogOf(id, epoch)
	if !ok {
		have := s.SessionLogEpochs(id)
		if len(have) == 0 {
			return fmt.Errorf("%s has no session log for epoch %d, and no stored session log for any epoch", id, epoch)
		}
		names := make([]string, len(have))
		for i, e := range have {
			names[i] = strconv.FormatUint(e, 10)
		}
		return fmt.Errorf("%s has no session log for epoch %d; epochs with one: %s", id, epoch, strings.Join(names, ", "))
	}
	data, err := blob(l.Log)
	if err != nil {
		return fmt.Errorf("the log of %s epoch %d (%s) is neither on this machine nor fetched from the hub: %w", id, epoch, l.Log, err)
	}
	if raw {
		_, err := w.Write(data)
		return err
	}
	var out strings.Builder
	if err := factory.RenderSessionLog(bytes.NewReader(data), &out); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s epoch %d session %s log %s (%d bytes)\n", id, epoch, plain(l.Session, false), l.Log, len(data))
	if l.Dropped > 0 {
		fmt.Fprintf(w, "dropped: %d bytes before the stored log\n", l.Dropped)
	}
	if l.Withheld != "" {
		fmt.Fprintf(w, "withheld: %s\n", plain(l.Withheld, false))
	}
	_, err = io.WriteString(w, plain(out.String(), true))
	return err
}

func buildShow(s *factory.State, id string, now time.Time, blob func(string) ([]byte, error)) (frame.Item, error) {
	return frame.ItemOf(s, id, now, blob)
}

// plain keeps ledger text out of terminal control sequences; multi keeps
// its line breaks (an output blob), otherwise it is one line.
func plain(s string, multi bool) string {
	return strings.Map(func(r rune) rune {
		if multi && (r == '\n' || r == '\t') {
			return r
		}
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
}

func writeShow(w io.Writer, v frame.Item) {
	p := func(format string, a ...any) {
		for i, x := range a {
			if s, ok := x.(string); ok {
				a[i] = plain(s, false)
			}
		}
		fmt.Fprintf(w, format, a...)
	}
	p("%s  %s  %s\n", v.ID, cmp.Or(v.Kind, "item"), v.Title)
	if v.Held == "stub" {
		p("state:     %s\n", v.State)
		p("station:   %s\n", cmp.Or(v.Station, "-"))
		p("digest:    %s\n", v.Digest)
		p("finished: held at the hub; run online for fields, gates and evidence\n")
		return
	}
	p("member:    %s\n", cmp.Or(v.Member, "-"))
	p("workflow:  %s\n", cmp.Or(v.Workflow, "-"))
	p("state:     %s\n", v.State)
	p("station:   %s\n", cmp.Or(v.Station, "-"))
	p("route:     %s\n", cmp.Or(strings.Join(v.Route, " -> "), "-"))
	if v.Category != "" || len(v.Tags) > 0 {
		p("labels:    %s %s\n", cmp.Or(v.Category, "-"), strings.Join(v.Tags, " "))
	}
	if v.Kind == factory.StoryKind {
		p("service:   %s\n", cmp.Or(v.Service, "-"))
	}
	if f := v.FollowUpOf; f != nil {
		p("follow-up of: %s\n", frame.ParentLine(f))
	}
	if v.Superseding != "" {
		p("supersedes: %s\n", v.Superseding)
	}
	if v.SupersededBy != "" {
		p("superseded by: %s\n", v.SupersededBy)
	}
	if v.Risk != "" {
		p("risk:      %s\n", v.Risk)
	}
	for _, line := range factory.AssessmentLines(v.Assessed) {
		p("%s\n", line)
	}
	for _, line := range factory.ApprovalLines(v.Approvals) {
		p("%s\n", line)
	}
	for _, c := range v.Criteria {
		p("  %s %s\n", c.ID, c.Text)
	}
	if v.Revision != "" {
		p("revision:  %s\n", v.Revision)
	}
	if v.Branch != "" || v.Pushed != "" {
		p("branch:    %s at %s\n", cmp.Or(v.Branch, "-"), cmp.Or(v.Pushed, "-"))
	}
	if l := v.Lease; l != nil {
		live := "expired"
		if l.Live {
			live = "live"
		}
		p("lease:     %s epoch %d until %s (%s) %s\n", l.Owner, l.Epoch, l.Until, live, l.Session)
	}
	for _, m := range v.Modes {
		p("mode:      %s\n", m.Line())
	}
	if v.Waiting != "" {
		p("waiting:   %s\n", v.Waiting)
	}
	if v.Pending != nil {
		for _, line := range v.Pending.Lines(100) {
			p("%s\n", line)
		}
	}
	if v.CarriedBy != "" {
		p("carried:   by candidate %s (satelle show %s)\n", v.CarriedBy, v.CarriedBy)
	}
	if h := v.Hold; h != nil {
		p("hold:      %s at %s\n", h.Obligation, cmp.Or(h.Station, "-"))
		if h.Reason != "" {
			p("  reason:   %s\n", h.Reason)
		}
		if h.Role != "" {
			p("  role:     %s\n", h.Role)
		}
		p("  recovery: %s\n", cmp.Or(h.Recovery, "-"))
	} else {
		p("hold:      none\n")
	}
	if len(v.Answers) > 0 {
		p("answers:\n")
		for _, a := range v.Answers {
			p("  #%d %s by %s\n", a.Sequence, cmp.Or(a.At, "-"), cmp.Or(a.By, "-"))
			p("    hold:   %s\n", a.HoldLine())
			p("    answer: %s\n", a.Text)
		}
	}
	if r := v.Request; r != nil {
		p("request:   %s %s (%s)\n", r.Kind, r.Status, cmp.Or(r.Role, "-"))
		p("  question: %s\n", r.Question)
		if len(r.Options) > 0 {
			p("  options:  %s\n", strings.Join(r.Options, " | "))
		}
		if r.Item != "" || r.Asker != "" {
			p("  item:     %s asked by %s\n", cmp.Or(r.Item, "-"), cmp.Or(r.Asker, "-"))
		}
		if r.Answer != "" {
			p("  answer:   %s by %s\n", r.Answer, r.AnsweredBy)
		}
	}
	if c := v.Candidate; c != nil {
		p("candidate:\n")
		p("  base:      %s\n", cmp.Or(c.Base, "-"))
		p("  revision:  %s\n", cmp.Or(c.Revision, "-"))
		if c.Branch != "" {
			p("  ref:       %s\n", c.Branch)
		}
		if c.Abandoned != "" {
			p("  abandoned: %s\n", c.Abandoned)
		}
		if c.Emptied != "" {
			p("  emptied:   %s\n", c.Emptied)
		}
		p("  carries:\n")
		for _, m := range c.Stories {
			p("    %s approved %s\n", m.ID, cmp.Or(m.Approved, "-"))
		}
		if len(c.Stories) == 0 {
			p("    none\n")
		}
		if len(c.Extracted) > 0 {
			p("  extracted: %s\n", strings.Join(c.Extracted, " "))
		}
		if len(c.Refs) > 0 {
			p("  refs:\n")
			for _, ref := range slices.Sorted(maps.Keys(c.Refs)) {
				p("    %s %s\n", ref, c.Refs[ref])
			}
		}
		for _, ps := range c.Passed {
			current := "void"
			if ps.Current {
				current = "current"
			}
			p("  passed:    %s on %s under policy %s (%s)\n", ps.Station, ps.Revision, ps.Policy, current)
		}
		if c.Failed != "" {
			p("  failed:    %s\n", c.Failed)
		}
		for _, pr := range c.Probes {
			p("  probed:    %s: %s %s\n", pr.Label(), pr.Result, cmp.Or(pr.Revision, "-"))
			if len(pr.Failing) > 0 {
				p("    failing: %s\n", strings.Join(pr.Failing, ", "))
			}
		}
		if pr := c.Probe; pr != nil {
			p("  probe:     %s waits for the gate slot since %s (%s)\n", factory.ProbeLabel(cmp.Or(pr.Without, pr.Alone), pr.Alone != ""), pr.Since, pr.Waited)
			if pr.Starved {
				p("  starved:   past its gates' timeout; the slot is held by %s\n", pr.Holder)
			}
		}
		l := c.Land
		p("  land:      %s", l.Status)
		if l.Revision != "" {
			p(" %s", l.Revision)
		}
		if l.Seq != 0 {
			p(" (#%d)", l.Seq)
		}
		if l.Repaired {
			p(" repaired")
		}
		p("\n")
		if l.Why != "" {
			p("    why:    %s\n", l.Why)
		}
		if l.Output != "" {
			p("    output: %s\n", l.Output)
		}
		if l.Text != "" {
			for _, line := range strings.Split(strings.TrimRight(plain(l.Text, true), "\n"), "\n") {
				fmt.Fprintf(w, "      | %s\n", line)
			}
		}
	}
	writeRecords(w, v.Records)
	writeStationTimes(w, v.StationTimes)
	writeSessions(w, v.Sessions)
	p("gate results:\n")
	for _, g := range v.Gates {
		p("  #%d %s %s %s %s %s", g.Seq, g.Station, g.Gate, g.Kind, g.Mode, g.Result)
		if g.Revision != "" {
			p(" on %.12s", g.Revision)
		}
		if g.Cause != "" {
			p(" (%s)", g.Cause)
		}
		p("\n")
		for _, f := range g.Findings {
			p("    finding %s: %s\n", f.ID, f.Text)
		}
		if g.Output != "" {
			p("    output %s\n", g.Output)
		}
	}
	if len(v.Gates) == 0 {
		p("  none\n")
	}
	p("evidence:\n")
	for _, e := range v.Evidence {
		where := "not on this machine"
		if e.Local {
			where = "local"
		}
		p("  #%d %s %s %s %s (%s)\n", e.Seq, e.Op, cmp.Or(e.Gate, "-"), e.Field, e.Digest, where)
	}
	if len(v.Evidence) == 0 {
		p("  none\n")
	}
}

func writeStationTimes(w io.Writer, times []factory.StationSplit) {
	if len(times) == 0 {
		return
	}
	fmt.Fprintf(w, "time at stations:\n")
	for _, t := range times {
		fmt.Fprintf(w, "  %s\n", plain(t.Line(), false))
	}
}

func writeSessions(w io.Writer, u *factory.SessionUsage) {
	fmt.Fprintf(w, "sessions:\n")
	if u == nil {
		fmt.Fprintf(w, "  none\n")
		return
	}
	for _, r := range u.Sessions {
		ended := ""
		if r.Ended == "" {
			ended = " (running)"
		}
		who := cmp.Or(r.Agent, "-")
		if r.Harness != "" {
			who += " (" + r.Harness + ")"
		}
		fmt.Fprintf(w, "  %s epoch %d %s %s %s%s: %s\n", plain(r.Station, false), r.Epoch, plain(cmp.Or(r.Session, "-"), false), plain(who, false),
			seconds(r.Seconds), ended, factory.UsageText(r.Usage))
	}
	for _, t := range u.Stations {
		fmt.Fprintf(w, "  total %s: %d sessions %s: %s\n", plain(t.Station, false), t.Sessions, seconds(t.Seconds), factory.UsageText(t.Usage))
	}
	fmt.Fprintf(w, "  total story: %d sessions %s: %s\n", u.Total.Sessions, seconds(u.Total.Seconds), factory.UsageText(u.Total.Usage))
}

func writeRecords(w io.Writer, records []factory.Record) {
	for _, r := range records {
		fmt.Fprintf(w, "record:    %s %s at %s round %d (%d bytes, seq %d)\n", plain(r.Name, false), r.SHA256, plain(r.Station, false), r.Round, r.Size, r.Seq)
	}
}
