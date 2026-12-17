package hub

import (
	"archive/tar"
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
		w := tar.NewWriter(io.MultiWriter(tmp, hash))
		if err := export(w, f, s, actor, !signIn); err != nil {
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
// the token files, one of which must be actor's. state.json is the ledger
// as the file store holds it, rendered from s when the factory keeps it in
// SQLite.
func export(w *tar.Writer, f *factory.Factory, s *factory.State, actor string, withTokens bool) error {
	ownerToken := false
	put := func(name string, data []byte) error {
		if int64(len(data)) > seedLimit(name) {
			return fmt.Errorf("invalid or oversized seed file %s", name)
		}
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err := w.Write(data)
		return err
	}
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
		return put(name, data)
	}
	state, err := f.StateFile(s)
	if err != nil {
		return err
	}
	if err := put("state.json", state); err != nil {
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
