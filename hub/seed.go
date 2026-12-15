package hub

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const (
	maxSeed  = 1 << 30
	maxState = 32 << 20
)

// Seed checks the deployment secret and empty destination before freezing
// the source. A lost POST reply must never result in two writable copies.
func (c *Client) Seed(ctx context.Context, f *factory.Factory, actor string) (Position, error) {
	var pos Position
	if _, err := c.call(ctx, "GET", "/v1/seed", nil, nil); err != nil {
		return pos, err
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
		if err := export(w, f, actor); err != nil {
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
	client := *c
	client.http = &transfer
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

func export(w *tar.Writer, f *factory.Factory, actor string) error {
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
	for _, dir := range []string{"tokens", "blobs"} {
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
	if !ownerToken {
		return fmt.Errorf("issue and save a token first: satelle hub token add %s", actor)
	}
	return nil
}
