package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/replica"
)

// storyNew raises a story from FILE ("-" for stdin), prints the ID the
// ledger mints and writes it back into FILE's front matter. A file carrying
// an id is refused: as already raised when the ledger holds it, else (exit 1,
// factory.ErrIDNotMinted) because ids are minted by Satelle only. The actor
// is -actor when given, else the principal mapped to this OS user. project is the .satelle
// directory whose satelle.toml declares the members ("" for a bare ledger).
// superseding names the open story this one replaces ("" none). At the
// applied limit on open work an agent's story is not raised: the deferral is
// recorded and the file is left as it is (SPEC 5).
func storyNew(ctx context.Context, dir, project, actor, path, superseding string) error {
	return storySubmit(ctx, dir, project, actor, path, superseding, "", false)
}

func storySubmit(ctx context.Context, dir, project, actor, path, superseding, followUpOf string, park bool) error {
	var data []byte
	var info os.FileInfo
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else if info, err = os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file (a symlink, directory or device); give the story file itself", path)
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	st, err := factory.ParseStory(data)
	if errors.Is(err, factory.ErrIDNotMinted) {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err != nil {
		return fmt.Errorf("%s: %w (satelle help stories shows the format)", path, err)
	}
	if superseding != "" {
		if err := personOnly("story new --superseding"); err != nil {
			return err
		}
	}
	st.Source = storySource(project, path)
	st.Superseding, st.Park, st.FollowUpOf = superseding, park, cmp.Or(followUpOf, sessionStory())
	f, actor, err := guardedLedger(dir, actor)
	if err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	// Before the first apply the working tree's satelle.toml names the
	// members; afterwards only the applied policy does, checked in the
	// ledger transaction (SPEC 13: editing .satelle/ changes nothing live).
	keep := s.KeepStoryFiles()
	if project != "" && s.Policy == nil {
		cfg, err := readSettings(project)
		if err != nil {
			return err
		}
		if cfg != nil {
			keep = cfg.keepStoryFiles()
			if _, ok := cfg.Members[st.Member]; !ok {
				var known []string
				for name := range cfg.Members {
					known = append(known, name)
				}
				sort.Strings(known)
				return refused(fmt.Errorf("%s: member %q is not declared in satelle.toml (members: %s)", path, st.Member, strings.Join(known, ", ")))
			}
		}
	}
	r, err := f.NewStory(actor, st)
	if errors.Is(err, factory.ErrIDNotMinted) {
		// Exit 1, nothing recorded: the file is wrong, not the raiser.
		return fmt.Errorf("%s: %w", path, err)
	}
	if err != nil {
		return refused(err)
	}
	fmt.Println(r.ID)
	printInboxOutcome(r.Item)
	switch {
	case r.Item == nil:
	case r.Item.AwaitsConfirmation() && r.Item.Unconfirmed.RaisedOverLimit():
		fmt.Fprintf(os.Stderr, "%s waits unconfirmed in the inbox for a principal with a role that confirms over the open limit: %s\n", r.ID, r.Item.Unconfirmed.OverLimit)
	case r.Item.AwaitsConfirmation() && r.Item.ParkedInInbox():
		fmt.Fprintf(os.Stderr, "%s parked and unconfirmed in the inbox: raising never queues a story; satelle story confirm %s confirms it and satelle unpark %s releases it\n", r.ID, r.ID, r.ID)
	case r.Item.AwaitsConfirmation():
		fmt.Fprintf(os.Stderr, "%s waits unconfirmed in the inbox: raising never queues a story; satelle story confirm %s (role orchestrator, operator or owner) queues it\n", r.ID, r.ID)
	case r.Item.ParkedInInbox():
		fmt.Fprintf(os.Stderr, "%s parked in the inbox; satelle story revise FILE --why REASON revises it, satelle unpark %s places it\n", r.ID, r.ID)
	}
	if r.Item != nil && r.Item.Station != "" {
		runLocalIntake(ctx, f, project, r.ID)
	}
	if path == "-" || st.ID != "" {
		return nil
	}
	if after, err := f.Snapshot(); err == nil && after.Policy != nil {
		keep = after.KeepStoryFiles()
	}
	if !keep {
		return dropRaisedFile(path, info, data, st.Source, r.ID)
	}
	if err := writeBackID(path, info, data, r.ID); err != nil {
		return fmt.Errorf("raised %s but could not write its id into %s: %w; add id = %q to the front matter by hand", r.ID, path, err, r.ID)
	}
	return nil
}

// storySource is the story file as the ledger records it: its path relative
// to the repository when inside it, else its absolute path, "-" for stdin.
func storySource(project, path string) string {
	if path == "-" {
		return "-"
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	if project != "" {
		// -dir may be relative (.satelle/runtime): compare absolute paths.
		repo, err := filepath.Abs(filepath.Dir(project))
		if err != nil {
			return filepath.ToSlash(abs)
		}
		if real, err := filepath.EvalSymlinks(repo); err == nil {
			repo = real
		}
		if rel, err := filepath.Rel(repo, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(abs)
}

func dropRaisedFile(path string, read os.FileInfo, data []byte, source, id string) error {
	if _, inside := factory.CheckoutPath(source); !inside {
		fmt.Fprintf(os.Stderr, "kept %s: it is outside the checkout; the ledger holds %s ([stories] keep_files = false), and satelle story export %s writes it out\n", path, id, id)
		return nil
	}
	if err := removeChecked(path, read, data); err != nil {
		return fmt.Errorf("raised %s but did not remove %s: %w; the ledger holds it (satelle story export %s), so delete the file by hand", id, path, err, id)
	}
	fmt.Fprintf(os.Stderr, "removed %s: the ledger is the only copy of %s ([stories] keep_files = false); satelle story export %s writes it out\n", source, id, id)
	return nil
}

func removeChecked(path string, read os.FileInfo, data []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(read, info) {
		return errors.New("the path is no longer the file that was read")
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, data) {
		return errors.New("the file changed while the story was raised; its edits are kept")
	}
	return os.Remove(path)
}

// writeBackID replaces FILE with what was read from it (data, from the
// regular file read) plus id = "ID" in the front matter, atomically and
// keeping its mode. The replacement is written and closed first; only then is
// the path checked (the same regular file, holding exactly data) and renamed
// at once, so an edit made at any point before the check is kept: the
// window left is the check-to-rename gap, not a file write.
func writeBackID(path string, read os.FileInfo, data []byte, id string) error {
	updated, err := factory.WithID(data, id)
	if err != nil {
		return err
	}
	return replaceChecked(path, read, data, updated)
}

// writeBackDone is writeBackID for story done: state and revision.
func writeBackDone(path string, read os.FileInfo, data []byte, revision string) error {
	updated, err := factory.WithDone(data, revision)
	if err != nil {
		return err
	}
	return replaceChecked(path, read, data, updated)
}

func replaceChecked(path string, read os.FileInfo, data, updated []byte) error {
	var err error
	tmp, err := os.CreateTemp(filepath.Dir(path), ".story-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(updated)
	if err == nil {
		err = tmp.Chmod(read.Mode().Perm())
	}
	if err == nil {
		err = hostfs.Sync(tmp)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	writeBackPrepared()
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(read, info) {
		return errors.New("the path is no longer the file that was read")
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, data) {
		return errors.New("the file changed while the story was raised; its edits are kept")
	}
	// Same-directory replacement, write-through on Windows (docs/PLATFORMS.md).
	return hostfs.Replace(tmp.Name(), path)
}

// writeBackPrepared runs between preparing the replacement and checking the
// path; tests use it to edit the file at that point.
var writeBackPrepared = func() {}

// principalForOSUser maps the OS user to the one principal declaring it.
// Locally this is attribution, not authentication (SPEC 15.4).
func principalForOSUser(f interface {
	Snapshot() (*factory.State, error)
}) (string, error) {
	owner, err := localOwner()
	if err != nil {
		return "", err
	}
	s, err := f.Snapshot()
	if err != nil {
		return "", err
	}
	var found []string
	for name, p := range s.Authority {
		if p.OSUser == owner.OSUser {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("no principal is mapped to OS user %q; use -actor or have a person add one", owner.OSUser)
	default:
		sort.Strings(found)
		return "", errors.New("OS user " + owner.OSUser + " maps to several principals (" + strings.Join(found, ", ") + "); use -actor")
	}
}

func runLocalIntake(ctx context.Context, f *replica.Store, project, id string) {
	if f.Local == nil || project == "" {
		return
	}
	f.Local.Origin = f.Origin
	if err := gate.Intake(ctx, f.Local, filepath.Dir(project), id); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %s placed but intake checks pending: %v\n", id, err)
	}
}

func sessionStory() string {
	if agentSession() == "" || os.Getenv("SATELLE_EPOCH") == "" {
		return ""
	}
	return os.Getenv("SATELLE_ITEM")
}

func cutFollowUpFlag(args []string) (rest []string, parent string, ok bool) {
	seen := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "--follow-up-of" || a == "-follow-up-of") && i+1 < len(args) && !seen:
			i++
			parent, seen = strings.TrimSpace(args[i]), true
		case strings.HasPrefix(a, "--follow-up-of=") && !seen:
			parent, seen = strings.TrimSpace(strings.TrimPrefix(a, "--follow-up-of=")), true
		case a == "--follow-up-of" || a == "-follow-up-of" || strings.HasPrefix(a, "--follow-up-of="):
			return nil, "", false
		default:
			rest = append(rest, a)
		}
	}
	return rest, parent, !seen || parent != ""
}

func cutParkFlag(args []string) ([]string, bool) {
	var rest []string
	park := false
	for _, a := range args {
		if a == "--park" || a == "-park" {
			park = true
			continue
		}
		rest = append(rest, a)
	}
	return rest, park
}

const reviseUsage = "usage: satelle story revise FILE --why REASON (FILE carries the id of a story in the inbox)"

func storyReviseArgs(args []string) (file, why string, err error) {
	seen := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case (a == "--why" || a == "-why") && i+1 < len(args) && !seen:
			i++
			why, seen = args[i], true
		case strings.HasPrefix(a, "--why=") && !seen:
			why, seen = strings.TrimPrefix(a, "--why="), true
		case !strings.HasPrefix(a, "-") && file == "":
			file = a
		default:
			return "", "", errors.New(reviseUsage)
		}
	}
	switch {
	case file == "":
		return "", "", errors.New(reviseUsage)
	case strings.TrimSpace(why) == "":
		return "", "", refused(errors.New("story revise needs --why REASON: every revision records why it was made"))
	}
	return file, strings.TrimSpace(why), nil
}

func storyRevise(ctx context.Context, dir, project, actor, path, why string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file (a symlink, directory or device); give the story file itself", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	st, err := factory.ParseStory(data)
	if err != nil {
		return fmt.Errorf("%s: %w (satelle help stories shows the format)", path, err)
	}
	if st.ID == "" {
		return refused(fmt.Errorf("%s carries no id; story revise revises the story its id names (satelle story export ID --out FILE writes it)", path))
	}
	f, actor, err := guardedLedger(dir, actor)
	if err != nil {
		return err
	}
	r, err := f.ReviseStory(actor, st, why)
	if errors.Is(err, factory.ErrIDNotMinted) {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err != nil {
		return refused(err)
	}
	fmt.Printf("%s revision %d recorded by %s\n", r.ID, r.Item.InboxRevision(), actor)
	printInboxOutcome(r.Item)
	switch {
	case r.Item.Station != "":
		fmt.Printf("%s placed at %s; acceptance is frozen\n", r.ID, r.Item.Station)
		runLocalIntake(ctx, f, project, r.ID)
	case r.Item.AwaitsConfirmation():
		fmt.Printf("%s stays unconfirmed in the inbox; satelle story confirm %s queues it (role orchestrator, operator or owner)\n", r.ID, r.ID)
	case r.Item.ParkedInInbox():
		fmt.Printf("%s stays parked in the inbox; satelle unpark %s places it\n", r.ID, r.ID)
	case r.Item.Returned != nil, r.Item.AwaitsAssessment():
	default:
		fmt.Printf("%s waits in the inbox: no applied workflow takes it yet\n", r.ID)
	}
	return nil
}

func printInboxOutcome(it *factory.Item) {
	if it != nil && it.AwaitsAssessment() {
		fmt.Fprintf(os.Stderr, "%s waits in the inbox for its risk assessment (gate %s of %s): a cold judge rates revision %d before it is placed\n",
			it.ID, it.Assessing.Gate, it.Assessing.Workflow, it.Assessing.Revision)
		return
	}
	if it == nil || it.Returned == nil {
		return
	}
	ret := it.Returned
	switch {
	case it.ParkedInInbox():
		return
	case it.HeldInInbox():
		fmt.Fprintf(os.Stderr, "%s is held in the inbox: revision %d failed the start gates of %s/%s and its rounds are spent (%d of %d); %s\n",
			it.ID, ret.Revision, ret.Workflow, ret.Station, ret.Round, ret.Rounds, it.Hold.Recovery)
	case it.InInbox():
		fmt.Fprintf(os.Stderr, "%s returned to the inbox: revision %d failed the start gates of %s/%s (round %d of %d); revise it with satelle story revise FILE --why REASON\n",
			it.ID, ret.Revision, ret.Workflow, ret.Station, ret.Round, ret.Rounds)
	case it.Station != "" && ret.Mode == "observe":
		fmt.Fprintf(os.Stderr, "%s placed in observe although revision %d fails the start gates of %s/%s (recorded would_refuse); acceptance is frozen, so a correction is a superseding story\n",
			it.ID, ret.Revision, ret.Workflow, ret.Station)
	default:
		return
	}
	for _, line := range factory.InboxFindingLines(ret) {
		fmt.Fprintln(os.Stderr, "  "+line)
	}
}
