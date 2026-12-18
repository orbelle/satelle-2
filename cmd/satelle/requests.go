package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/tui"
	"golang.org/x/term"
)

type actRunner func(ctx context.Context, dir string, act []string) (string, error)

func runAct(ctx context.Context, dir string, act []string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, self, append([]string{"-dir", dir}, act...)...)
	cmd.Stdin = os.Stdin
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func hubReadAnswerer(context.Context, frame.Approval, string) (string, error) {
	return "", refused(errors.New("a hub read cannot answer; run satelle tui in a checkout joined to this hub"))
}

func interactiveStdin() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

func requestAnswerer(dir string, interactive func() bool, run actRunner) tui.Answerer {
	return func(ctx context.Context, req frame.Approval, choice string) (string, error) {
		if os.Getenv("SATELLE_ITEM") != "" {
			return "", refused(errors.New("answering is a person's act; SATELLE_ITEM is set, so this is not an operator (SPEC 15.4)"))
		}
		if err := personAct("answering", "a person with the request's role"); err != nil {
			return "", err
		}
		if !interactive() {
			return "", refused(errors.New("answering is a person's act and needs an interactive terminal"))
		}
		f, actor, err := openLedger(dir, "")
		if err != nil {
			return "", err
		}
		s, err := f.Snapshot()
		if err != nil {
			return "", err
		}
		it := s.Items[req.ID]
		if it == nil || it.Andon == nil {
			return "", fmt.Errorf("no request %s", req.ID)
		}
		act := it.Andon.ActFor(choice)
		if len(act) == 0 {
			if err := f.Answer(actor, req.ID, choice, ""); err != nil {
				return "", refused(err)
			}
			return fmt.Sprintf("%s answered %q by %s", req.ID, choice, actor), nil
		}
		if err := f.AnswerAct(actor, req.ID, choice); err != nil {
			return "", refused(err)
		}
		line := "satelle " + strings.Join(act, " ")
		output, runErr := run(ctx, dir, act)
		outcome := factory.ActOutcome{Output: output}
		if runErr != nil {
			outcome.Error = strings.TrimSpace(runErr.Error() + ": " + lastLine(output))
		}
		after, actor, err := openLedger(dir, "")
		if err == nil {
			err = after.RecordAct(actor, req.ID, outcome)
		}
		if err != nil {
			return "", fmt.Errorf("%s ran (%s) but its outcome was not recorded: %w", line, cmp.Or(outcome.Error, "ok"), err)
		}
		if runErr != nil {
			return "", fmt.Errorf("%s failed: %s; the answer and the failure are recorded and %s stays open", line, outcome.Error, req.ID)
		}
		receipt := ""
		if s, err := after.Snapshot(); err == nil && s.Items[req.ID] != nil && s.Items[req.ID].Andon != nil {
			receipt = s.Items[req.ID].Andon.Receipt
		}
		return fmt.Sprintf("%s %s by %s: %s: %s (%s)", req.ID, choice, actor, line, lastLine(output), receipt), nil
	}
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return s
}
