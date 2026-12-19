package factory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	OpCheckRun  = "check.run"
	CheckClosed = "closed"
)

type CheckRun struct {
	Member     string   `json:"member"`
	Workflow   string   `json:"workflow"`
	Branch     string   `json:"branch"`
	Pull       int      `json:"pull,omitempty"`
	Repo       string   `json:"repo,omitempty"`
	Run        int64    `json:"run"`
	Attempt    int      `json:"attempt,omitempty"`
	URL        string   `json:"url,omitempty"`
	Commit     string   `json:"commit,omitempty"`
	Conclusion string   `json:"conclusion"`
	Failing    []string `json:"failing,omitempty"`
	At         string   `json:"at,omitempty"`
}

func (r CheckRun) Failed() bool {
	switch r.Conclusion {
	case "failure", "timed_out", "startup_failure":
		return true
	}
	return false
}

func (r CheckRun) Passed() bool {
	return r.Conclusion == "success" || r.Conclusion == CheckClosed
}

func (r CheckRun) Key() string {
	return r.Member + "\x00" + r.Workflow + "\x00" + r.Branch
}

func (r CheckRun) Same(o CheckRun) bool {
	return r.Key() == o.Key() && r.Run == o.Run && r.Attempt == o.Attempt && r.Conclusion == o.Conclusion
}

func (r CheckRun) Where() string {
	if r.Pull > 0 {
		return fmt.Sprintf("pull request #%d (%s) of %s", r.Pull, r.Branch, r.Member)
	}
	return r.Branch + " of " + r.Member
}

func (r CheckRun) Line() string {
	line := fmt.Sprintf("%s run %d on %s failed (%s) at commit %s: %s", r.Workflow, r.Run, r.Where(), r.Conclusion, short(r.Commit), r.URL)
	if len(r.Failing) > 0 {
		line += "; failing: " + strings.Join(r.Failing, ", ")
	}
	return line
}

func (r CheckRun) valid() error {
	switch {
	case r.Member == "" || r.Workflow == "" || r.Branch == "":
		return errors.New("check run needs a member, a workflow and a branch")
	case r.Run <= 0:
		return errors.New("check run needs its run id")
	case !r.Failed() && !r.Passed():
		return fmt.Errorf("check run conclusion %q is neither failed nor passed", r.Conclusion)
	}
	return nil
}

func (f *Factory) RecordCheckRun(r CheckRun) (bool, error) {
	r.At = ""
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false
		if err := r.valid(); err != nil {
			return err
		}
		latest, known := s.LatestCheckRun(r.Member, r.Workflow, r.Branch)
		if known && latest.Same(r) || !r.Failed() && (!known || !latest.Failed()) {
			return errUnchanged
		}
		s.record("satelle", OpCheckRun, "", "", mustJSON(r))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

func (s *State) checkRuns() map[string]CheckRun {
	out := map[string]CheckRun{}
	for _, e := range s.bodies() {
		if e.Operation != OpCheckRun {
			continue
		}
		var r CheckRun
		if json.Unmarshal([]byte(e.Evidence), &r) != nil {
			continue
		}
		r.At = e.At
		out[r.Key()] = r
	}
	return out
}

func (s *State) LatestCheckRun(member, workflow, branch string) (CheckRun, bool) {
	r, ok := s.checkRuns()[CheckRun{Member: member, Workflow: workflow, Branch: branch}.Key()]
	return r, ok
}

func (s *State) CheckFailures() []CheckRun {
	var out []CheckRun
	for _, r := range s.checkRuns() {
		if r.Failed() {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b CheckRun) int {
		return cmp.Or(strings.Compare(a.At, b.At), strings.Compare(a.Key(), b.Key()))
	})
	return out
}
