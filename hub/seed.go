package hub

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	maxSeed  = 1 << 30
	maxState = 32 << 20
)

const SeedFormat = 2

const (
	seedManifest     = "seed.json"
	seedState        = "state.json"
	seedEvents       = "events.jsonl"
	seedObservations = "observations.jsonl"
	maxManifest      = 4096
	renderPage       = 10000
)

type seedHeader struct {
	Format int `json:"format"`
}

// Seed checks the deployment secret and empty destination before freezing
// the source. A lost POST reply must never result in two writable copies.
// The archive carries the token files, one of them actor's (token-file mode).
func (c *Client) Seed(ctx context.Context, f *factory.Factory, actor string) (Position, error) {
	return c.seed(ctx, f, actor, false)
}

// SeedSignedIn seeds a sign-in hub (satelle-server) awaiting its owner with the
// pending owner's sign-in credential (SPEC 17.3). The archive carries no
// tokens/ directory, so no hub token add comes first. Before the source is
// frozen it checks that the hub's pending owner is actor, a person with role
// owner on the local ledger, which the hub requires of the seeded ledger.
func (c *Client) SeedSignedIn(ctx context.Context, f *factory.Factory, actor string) (Position, error) {
	return c.seed(ctx, f, actor, true)
}

// Init starts a blank ledger named name on a sign-in hub awaiting its owner,
// owned by the pending owner (SPEC 17.3).
func (c *Client) Init(ctx context.Context, name string) (Reply, error) {
	b, err := json.Marshal(InitRequest{Name: name})
	if err != nil {
		return Reply{}, err
	}
	return c.call(ctx, "POST", InitPath, bytes.NewReader(b), nil)
}

type SeedOptions struct {
	SignIn          bool
	ReplaceBlank    bool
	ReplaceUnseeded bool
	Backup          string
}

type Seeding struct {
	Seeded Position
	Hosted Position
	Backup Position
}

func (c *Client) Info(ctx context.Context) (Reply, error) {
	rep, err := c.call(ctx, "GET", InfoPath, nil, nil)
	if err == nil && rep.Info == nil {
		err = errors.New("the hub did not describe itself")
	}
	return rep, err
}

func (c *Client) Retire(ctx context.Context, seeded Position, host string) (Reply, error) {
	return c.Command(ctx, Command{Op: OpHubRetire, Seeded: &seeded, Host: host, Origin: factory.Origin{Host: host}})
}

func (c *Client) seed(ctx context.Context, f *factory.Factory, actor string, signIn bool) (Position, error) {
	out, err := c.SeedWith(ctx, f, actor, SeedOptions{SignIn: signIn})
	return out.Seeded, err
}

func (c *Client) SeedWith(ctx context.Context, f *factory.Factory, actor string, opts SeedOptions) (Seeding, error) {
	var out Seeding
	var pre Reply
	var err error
	replacing := opts.ReplaceBlank || opts.ReplaceUnseeded
	if opts.ReplaceBlank && opts.ReplaceUnseeded {
		return out, errors.New("--replace-blank and --replace-unseeded are one seed each: give one")
	}
	if replacing {
		pre, err = c.Info(ctx)
		if err != nil {
			return out, err
		}
		flag, feature, states := "--replace-blank", FeatureReplaceBlank, []string{HubBlank}
		if opts.ReplaceUnseeded {
			flag, feature, states = "--replace-unseeded", FeatureReplaceUnseeded, []string{HubBlank, HubUnseeded}
		}
		switch {
		case pre.Info.State == HubAwaitingOwner:
			return out, fmt.Errorf("the hub awaits its owner: seed it without %s", flag)
		case !slices.Contains(pre.Info.Features, feature):
			return out, fmt.Errorf("the hub does not accept a seed over its ledger (no %s)", feature)
		case pre.Info.State == HubUnseeded && !opts.ReplaceUnseeded:
			return out, fmt.Errorf("the hub's ledger is not blank: %s; seed over it with --replace-unseeded", pre.Info.Detail)
		case !slices.Contains(states, pre.Info.State) && opts.ReplaceUnseeded:
			return out, fmt.Errorf("the hub's ledger is neither blank nor unseeded work: %s", pre.Info.Detail)
		case !slices.Contains(states, pre.Info.State):
			return out, fmt.Errorf("the hub's ledger is not blank: %s", pre.Info.Detail)
		case !pre.Info.Grant.SeedsAsOwner(pre.Info.Credential):
			return out, errors.New(SeedCredentialRefusal(ErrNotBoundOwner, pre.Info.Credential, pre.Info.Grant))
		case pre.Info.Owner != actor:
			return out, fmt.Errorf("the hub's bound owner is %q, but this ledger's owner here is %q", pre.Info.Owner, actor)
		}
	} else if pre, err = c.call(ctx, "GET", "/v1/seed", nil, nil); err != nil {
		return out, err
	}
	if opts.SignIn {
		if pre.Principal != actor {
			return out, fmt.Errorf("the hub awaits owner %q, but this ledger's owner here is %q", pre.Principal, actor)
		}
		s, err := f.Snapshot()
		if err != nil {
			return out, err
		}
		if p, ok := s.Authority[actor]; !ok || !p.Person || kernel.Require(s.Authority, actor, "owner") != nil {
			return out, fmt.Errorf("%q is not a person with role owner on this ledger", actor)
		}
	}
	tmp, err := os.CreateTemp(f.Dir, ".seed-")
	if err != nil {
		return out, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	hash := sha256.New()
	err = f.Retire(actor, c.url, func(s *factory.State) error {
		out.Seeded = At(s)
		if _, err := s.VerifyObservations(); err != nil {
			return fmt.Errorf("the observation log would not verify at the hub (satelle doctor reports it): %w", err)
		}
		if opts.Backup != "" {
			if out.Backup, err = Backup(f.Dir, opts.Backup, out.Seeded); err != nil {
				return err
			}
		}
		w := tar.NewWriter(io.MultiWriter(tmp, hash))
		head, err := writeSeed(w, f, actor, !opts.SignIn)
		if err != nil {
			return err
		}
		if head != (factory.Head{Seq: out.Seeded.Head.Seq, Hash: out.Seeded.Head.Hash}) {
			return fmt.Errorf("the seed rendered head %d, but the ledger is at %d", head.Seq, out.Seeded.Head.Seq)
		}
		if err := w.Close(); err != nil {
			return err
		}
		size, err := tmp.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		if size > maxSeed {
			return errors.New("seed exceeds 1 GiB")
		}
		_, err = tmp.Seek(0, io.SeekStart)
		return err
	})
	if err != nil {
		return out, err
	}
	transfer := *c.http
	transfer.Timeout = 5 * time.Minute
	client := &Client{url: c.url, http: &transfer, token: c.bearer(), refresh: c.refresh}
	path := fmt.Sprintf("/v1/seed/sha256:%x", hash.Sum(nil))
	switch {
	case opts.ReplaceBlank:
		path = fmt.Sprintf("%ssha256:%x", ReplaceBlankPath, hash.Sum(nil))
	case opts.ReplaceUnseeded:
		path = fmt.Sprintf("%ssha256:%x", ReplaceUnseededPath, hash.Sum(nil))
	}
	reply, err := client.call(ctx, "POST", path, tmp, nil)
	if err == nil {
		out.Hosted = reply.Position
		err = c.checkSeeded(ctx, out.Seeded, reply.Position, replacing)
	}
	if err != nil {
		return out, fmt.Errorf("local writer retired; verify the hosted head before retrying hub seed at the same URL: %w", err)
	}
	return out, nil
}

func (c *Client) checkSeeded(ctx context.Context, seeded, hosted Position, replaced bool) error {
	if !replaced {
		if hosted != seeded {
			return ErrDiverged
		}
		return nil
	}
	if hosted.Hub != seeded.Hub || hosted.Head.Seq <= seeded.Head.Seq {
		return ErrDiverged
	}
	rep, err := c.call(ctx, "GET", fmt.Sprintf("/v1/events?after=%d", seeded.Head.Seq), nil, nil)
	if err != nil {
		return err
	}
	if rep.Prev != seeded.Head.Hash || uint64(len(rep.Events)) != hosted.Head.Seq-seeded.Head.Seq {
		return ErrDiverged
	}
	last := rep.Events[len(rep.Events)-1]
	if last.Op != factory.OpHubSeeded || last.Hash != hosted.Head.Hash {
		return ErrDiverged
	}
	for _, e := range rep.Events[:len(rep.Events)-1] {
		if e.Op != factory.OpSeal {
			return ErrDiverged
		}
	}
	return nil
}

func Backup(runtime, dst string, at Position) (Position, error) {
	if _, err := os.Lstat(dst); err == nil {
		s, err := factory.ReadSnapshot(dst)
		if err != nil {
			return Position{}, fmt.Errorf("%s exists and holds no readable ledger: move it away first: %w", dst, err)
		}
		if got := At(s); got != at {
			return Position{}, fmt.Errorf("%s holds a ledger at %d %s, not this one's head %d %s: move it away first", dst, got.Head.Seq, got.Head.Hash, at.Head.Seq, at.Head.Hash)
		}
		return at, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Position{}, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".runtime-backup-")
	if err != nil {
		return Position{}, err
	}
	defer os.RemoveAll(tmp)
	err = filepath.WalkDir(runtime, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(runtime, path)
		if err != nil || rel == "." {
			return err
		}
		if strings.HasPrefix(d.Name(), ".seed-") {
			return nil
		}
		target := filepath.Join(tmp, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.Mkdir(target, info.Mode().Perm()|0700)
		case d.Type()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyFile(path, target, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		return Position{}, err
	}
	s, err := factory.ReadSnapshot(tmp)
	if err != nil {
		return Position{}, err
	}
	if got := At(s); got != at {
		return Position{}, fmt.Errorf("the backup holds %d %s, the ledger %d %s", got.Head.Seq, got.Head.Hash, at.Head.Seq, at.Head.Hash)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return Position{}, err
	}
	return at, nil
}

func copyFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm|0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, hostfs.Sync(out), out.Close())
}

func seedLimit(name string, format int) int64 {
	switch name {
	case seedState:
		return maxState
	case seedEvents, seedObservations:
		if format == SeedFormat {
			return maxSeed
		}
		return 0
	}
	dir, id, ok := strings.Cut(name, "/")
	if ok && factory.ValidBlobDigest("sha256:"+id) {
		switch dir {
		case "tokens":
			return 4096
		case "blobs":
			return MaxBlob
		}
	}
	return 0
}

func export(w *tar.Writer, f *factory.Factory, actor string, withTokens bool) error {
	_, err := writeSeed(w, f, actor, withTokens)
	return err
}

func writeSeed(w *tar.Writer, f *factory.Factory, actor string, withTokens bool) (factory.Head, error) {
	head, err := renderLedger(w, f)
	if err != nil {
		return head, err
	}
	ownerToken := false
	add := func(name string) error {
		path := filepath.Join(f.Dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > seedLimit(name, SeedFormat) {
			return fmt.Errorf("invalid or oversized seed file %s", name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasPrefix(name, "blobs/") && factory.BlobDigest(data)[7:] != filepath.Base(name) {
			return fmt.Errorf("corrupt blob %s", name)
		}
		if strings.HasPrefix(name, "tokens/") && string(data) == actor {
			ownerToken = true
		}
		return writePart(w, name, data)
	}
	dirs := []string{"blobs"}
	if withTokens {
		dirs = []string{"tokens", "blobs"}
	}
	for _, dir := range dirs {
		path := filepath.Join(f.Dir, dir)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() {
			return head, fmt.Errorf("invalid %s directory", dir)
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return head, err
		}
		for _, e := range entries {
			name := dir + "/" + e.Name()
			if seedLimit(name, SeedFormat) == 0 {
				continue
			}
			if err := add(name); err != nil {
				return head, err
			}
		}
	}
	if withTokens && !ownerToken {
		return head, fmt.Errorf("issue and save a token first: satelle hub token add %s", actor)
	}
	return head, nil
}

func writePart(w *tar.Writer, name string, data []byte) error {
	if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data))}); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func renderLedger(w *tar.Writer, f *factory.Factory) (factory.Head, error) {
	store := f.LedgerStore()
	head, state, err := store.LoadHead()
	if err != nil {
		return head, err
	}
	if err := factory.CheckSealed(head, state); err != nil {
		return head, fmt.Errorf("%s: %w", seedState, err)
	}
	sealed, err := json.Marshal(state)
	if err != nil {
		return head, err
	}
	if len(sealed) > maxState {
		return head, fmt.Errorf("%s: the sealed state is %d bytes, over the seed's limit of %d", seedState, len(sealed), maxState)
	}
	manifest, err := json.Marshal(seedHeader{Format: SeedFormat})
	if err != nil {
		return head, err
	}
	if err := writePart(w, seedManifest, manifest); err != nil {
		return head, err
	}
	if err := writePart(w, seedState, sealed); err != nil {
		return head, err
	}
	if err := renderEvents(w, store, head, f.Dir); err != nil {
		return head, err
	}
	_, err = f.ReadObservationLog(func(log io.Reader, size int64) error {
		if err := w.WriteHeader(&tar.Header{Name: seedObservations, Mode: 0600, Size: size}); err != nil {
			return err
		}
		_, err := io.Copy(w, log)
		return err
	})
	return head, err
}

func renderEvents(w *tar.Writer, store factory.LedgerStore, head factory.Head, scratch string) error {
	tmp, err := os.CreateTemp(scratch, ".seed-events-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	out := bufio.NewWriter(tmp)
	at := factory.Head{}
	for at.Seq < head.Seq {
		page, err := store.ReadEvents(at.Seq, int(min(head.Seq-at.Seq, renderPage)))
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return fmt.Errorf("%s: the store holds no events after %d, but its head is %d", seedEvents, at.Seq, head.Seq)
		}
		if err := factory.VerifyOnto(at, page); err != nil {
			return fmt.Errorf("%s: %w", seedEvents, err)
		}
		for _, e := range page {
			line, err := eventLine(e)
			if err != nil {
				return err
			}
			if _, err := out.Write(line); err != nil {
				return err
			}
		}
		last := page[len(page)-1]
		at = factory.Head{Seq: last.Sequence, Hash: last.Hash}
	}
	if at != head {
		return fmt.Errorf("%s: the events end at %d, not at the head %d the state is sealed to", seedEvents, at.Seq, head.Seq)
	}
	if err := out.Flush(); err != nil {
		return err
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := w.WriteHeader(&tar.Header{Name: seedEvents, Mode: 0600, Size: size}); err != nil {
		return err
	}
	_, err = io.CopyN(w, tmp, size)
	return err
}

func eventLine(e factory.Event) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(Event{e.Envelope(), e.Hash}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type SeedPart struct {
	Name  string
	Files int
	Bytes int64
}

type SeedReport struct {
	Format int
	Head   factory.Head
	Parts  []SeedPart
	Bytes  int64
}

const (
	MaxSeed  = maxSeed
	MaxState = maxState
)

func CheckSeed(f *factory.Factory, actor string, withTokens bool) (SeedReport, error) {
	s, err := f.Snapshot()
	if err != nil {
		return SeedReport{}, err
	}
	if _, err := s.VerifyObservations(); err != nil {
		return SeedReport{}, fmt.Errorf("the observation log would not verify at the hub (satelle doctor reports it): %w", err)
	}
	tmp, err := os.CreateTemp(f.Dir, ".seed-check-")
	if err != nil {
		return SeedReport{}, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	w := tar.NewWriter(tmp)
	if _, err := writeSeed(w, f, actor, withTokens); err != nil {
		return SeedReport{}, err
	}
	if err := w.Close(); err != nil {
		return SeedReport{}, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return SeedReport{}, err
	}
	return InspectSeed(tmp)
}

func InspectSeed(r io.Reader) (SeedReport, error) {
	counted := &countingReader{r: r}
	tr := tar.NewReader(counted)
	report := SeedReport{Format: 1}
	index := map[string]int{}
	var state *factory.State
	for first := true; ; first = false {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return report, err
		}
		name := h.Name
		if dir, _, ok := strings.Cut(h.Name, "/"); ok {
			name = dir + "/"
		}
		if _, ok := index[name]; !ok {
			index[name] = len(report.Parts)
			report.Parts = append(report.Parts, SeedPart{Name: name})
		}
		part := &report.Parts[index[name]]
		part.Files++
		part.Bytes += h.Size
		switch {
		case first && h.Name == seedManifest:
			if report.Format, err = readManifest(io.LimitReader(tr, maxManifest)); err != nil {
				return report, err
			}
		case h.Name == seedEvents:
			if report.Head, err = lastEvent(tr); err != nil {
				return report, err
			}
		case h.Name == seedState && report.Format == 1:
			var s factory.State
			if err := json.NewDecoder(io.LimitReader(tr, maxState)).Decode(&s); err != nil {
				return report, fmt.Errorf("%s: %w", seedState, err)
			}
			state = &s
		}
	}
	if _, err := io.Copy(io.Discard, counted); err != nil {
		return report, err
	}
	if state != nil {
		report.Head = factory.HeadOf(state.Events)
	}
	report.Bytes = counted.n
	return report, nil
}

func lastEvent(r io.Reader) (factory.Head, error) {
	lines := bufio.NewReaderSize(r, 1<<16)
	var last []byte
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 0 {
			last = line
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return factory.Head{}, err
		}
	}
	if last == nil {
		return factory.Head{}, nil
	}
	e, err := parseEventLine(last)
	if err != nil {
		return factory.Head{}, fmt.Errorf("%s: the last line: %w", seedEvents, err)
	}
	return factory.Head{Seq: e.Sequence, Hash: e.Hash}, nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
