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
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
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

// SeedSignedIn seeds a sign-in hub (satelle-dev) awaiting its owner with the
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

func (c *Client) seed(ctx context.Context, f *factory.Factory, actor string, signIn bool) (Position, error) {
	var pos Position
	pre, err := c.call(ctx, "GET", "/v1/seed", nil, nil)
	if err != nil {
		return pos, err
	}
	if signIn {
		if pre.Principal != actor {
			return pos, fmt.Errorf("the hub awaits owner %q, but this ledger's owner here is %q", pre.Principal, actor)
		}
		s, err := f.Snapshot()
		if err != nil {
			return pos, err
		}
		if p, ok := s.Authority[actor]; !ok || !p.Person || kernel.Require(s.Authority, actor, "owner") != nil {
			return pos, fmt.Errorf("%q is not a person with role owner on this ledger", actor)
		}
	}
	tmp, err := os.CreateTemp(f.Dir, ".seed-")
	if err != nil {
		return pos, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	hash := sha256.New()
	err = f.Retire(actor, c.url, func(s *factory.State) error {
		pos = At(s)
		if _, err := s.VerifyObservations(); err != nil {
			return fmt.Errorf("the observation log would not verify at the hub (satelle doctor reports it): %w", err)
		}
		w := tar.NewWriter(io.MultiWriter(tmp, hash))
		head, err := writeSeed(w, f, actor, !signIn)
		if err != nil {
			return err
		}
		if head != (factory.Head{Seq: pos.Head.Seq, Hash: pos.Head.Hash}) {
			return fmt.Errorf("the seed rendered head %d, but the ledger is at %d", head.Seq, pos.Head.Seq)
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
		return pos, err
	}
	transfer := *c.http
	transfer.Timeout = 5 * time.Minute
	client := &Client{url: c.url, http: &transfer, token: c.bearer(), refresh: c.refresh}
	reply, err := client.call(ctx, "POST", fmt.Sprintf("/v1/seed/sha256:%x", hash.Sum(nil)), tmp, nil)
	if err == nil && reply.Position != pos {
		err = ErrDiverged
	}
	if err != nil {
		return pos, fmt.Errorf("local writer retired; verify the hosted head before retrying hub seed at the same URL: %w", err)
	}
	return pos, nil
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
