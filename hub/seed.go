package hub

import (
	"archive/tar"
	"bytes"
	"cmp"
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
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	maxSeed  = 1 << 30
	maxState = 32 << 20
)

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

type SeedOptions struct {
	SignIn       bool
	ReplaceBlank bool
	Backup       string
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
	if opts.ReplaceBlank {
		pre, err = c.Info(ctx)
		if err != nil {
			return out, err
		}
		switch {
		case pre.Info.State == HubAwaitingOwner:
			return out, errors.New("the hub awaits its owner: seed it without --replace-blank")
		case !slices.Contains(pre.Info.Features, FeatureReplaceBlank):
			return out, errors.New("the hub does not accept a seed over its blank ledger")
		case pre.Info.State != HubBlank:
			return out, fmt.Errorf("the hub's ledger is not blank: %s", pre.Info.Detail)
		case pre.Info.Credential != KindPerson:
			return out, fmt.Errorf("%v: the hub sees a %s credential, not the owner's own sign-in", ErrNotBoundOwner, cmp.Or(pre.Info.Credential, "unknown"))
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
		if opts.Backup != "" {
			if out.Backup, err = Backup(f.Dir, opts.Backup, out.Seeded); err != nil {
				return err
			}
		}
		w := tar.NewWriter(io.MultiWriter(tmp, hash))
		if err := export(w, f, actor, !opts.SignIn); err != nil {
			return err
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
	if opts.ReplaceBlank {
		path = fmt.Sprintf("%ssha256:%x", ReplaceBlankPath, hash.Sum(nil))
	}
	reply, err := client.call(ctx, "POST", path, tmp, nil)
	if err == nil {
		out.Hosted = reply.Position
		err = c.checkSeeded(ctx, out.Seeded, reply.Position, opts.ReplaceBlank)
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
	return errors.Join(err, out.Sync(), out.Close())
}

func seedLimit(name string) int64 {
	if name == "state.json" {
		return maxState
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

// export writes the seed archive: state.json, the blobs and, withTokens,
// the token files, one of which must be actor's.
func export(w *tar.Writer, f *factory.Factory, actor string, withTokens bool) error {
	ownerToken := false
	add := func(name string) error {
		path := filepath.Join(f.Dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > seedLimit(name) {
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
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := add("state.json"); err != nil {
		return err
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
			return fmt.Errorf("invalid %s directory", dir)
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := dir + "/" + e.Name()
			if seedLimit(name) == 0 {
				continue
			}
			if err := add(name); err != nil {
				return err
			}
		}
	}
	if withTokens && !ownerToken {
		return fmt.Errorf("issue and save a token first: satelle hub token add %s", actor)
	}
	return nil
}
