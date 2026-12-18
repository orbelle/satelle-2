package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type FS struct {
	Dir   string
	Limit int64
}

func (s FS) path(digest string) string { return filepath.Join(s.Dir, Hex(digest)) }

func (s FS) Put(_ context.Context, body io.Reader, want string) (Blob, error) {
	sp, err := Spool(s.Dir, body, want, s.Limit)
	if err != nil {
		return Blob{}, err
	}
	defer sp.Discard()
	err = os.Link(sp.Name(), s.path(sp.Digest))
	if errors.Is(err, os.ErrExist) {
		err = s.same(sp.Digest)
	}
	if err != nil {
		return Blob{}, err
	}
	return sp.Blob, nil
}

func (s FS) same(digest string) error {
	f, err := os.Open(s.path(digest))
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := copyHashed(io.Discard, f, 0)
	if err != nil {
		return err
	}
	if b.Digest != digest {
		return fmt.Errorf("blob %s: a different file is already at its path", digest)
	}
	return nil
}

func (s FS) Open(_ context.Context, digest string) (io.ReadCloser, error) {
	if err := checkDigest(digest); err != nil {
		return nil, err
	}
	f, err := os.Open(s.path(digest))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
}

func (s FS) Has(_ context.Context, digest string) (bool, error) {
	if err := checkDigest(digest); err != nil {
		return false, err
	}
	_, err := os.Lstat(s.path(digest))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s FS) Digests(_ context.Context) ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var held []string
	for _, e := range entries {
		if Valid("sha256:" + e.Name()) {
			held = append(held, "sha256:"+e.Name())
		}
	}
	return held, nil
}

func (s FS) HoldsAny(_ context.Context) (bool, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if Valid("sha256:" + e.Name()) {
			return true, nil
		}
	}
	return false, nil
}
