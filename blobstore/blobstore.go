package blobstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"regexp"

	"github.com/orbelle/satelle/v2/internal/hostfs"
)

const MaxSize = 16 << 20

var (
	ErrNotFound = errors.New("blob not found")
	ErrMismatch = errors.New("blob digest mismatch")
	ErrTooLarge = fmt.Errorf("blob over the %d MiB limit", MaxSize>>20)
	ErrInvalid  = errors.New("invalid blob digest")

	ErrUnavailable = errors.New("blob store unavailable")
)

type Blob struct {
	Digest string
	Size   int64
}

type Store interface {
	Put(ctx context.Context, body io.Reader, want string) (Blob, error)
	Open(ctx context.Context, digest string) (io.ReadCloser, error)
	Has(ctx context.Context, digest string) (bool, error)
}

type Prober interface {
	Probe(ctx context.Context) error
}

type Holder interface {
	HoldsAny(ctx context.Context) (bool, error)
}

type Lister interface {
	Digests(ctx context.Context) ([]string, error)
}

var digestShape = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func Valid(digest string) bool { return digestShape.MatchString(digest) }

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func Hex(digest string) string { return digest[len("sha256:"):] }

func Key(digest string) string {
	h := Hex(digest)
	return "sha256/" + h[:2] + "/" + h
}

func checkWant(want string) error {
	if want != "" && !Valid(want) {
		return ErrInvalid
	}
	return nil
}

func checkDigest(digest string) error {
	if !Valid(digest) {
		return ErrInvalid
	}
	return nil
}

type Spooled struct {
	*os.File
	Blob
}

func (s *Spooled) Discard() {
	s.File.Close()
	os.Remove(s.File.Name())
}

func Spool(dir string, body io.Reader, want string, limit int64) (*Spooled, error) {
	if err := checkWant(want); err != nil {
		return nil, err
	}
	if dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	f, err := os.CreateTemp(dir, ".spool-")
	if err != nil {
		return nil, err
	}
	s := &Spooled{File: f}
	b, err := copyHashed(f, body, limit)
	if err == nil {
		err = hostfs.Sync(f)
	}
	if err == nil && want != "" && b.Digest != want {
		err = ErrMismatch
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		s.Discard()
		return nil, err
	}
	s.Blob = b
	return s, nil
}

func copyHashed(w io.Writer, body io.Reader, limit int64) (Blob, error) {
	h := sha256.New()
	if limit > 0 {
		body = io.LimitReader(body, limit+1)
	}
	n, err := io.Copy(io.MultiWriter(w, h), body)
	if err != nil {
		var over *http.MaxBytesError
		if errors.As(err, &over) {
			return Blob{}, ErrTooLarge
		}
		return Blob{}, err
	}
	if limit > 0 && n > limit {
		return Blob{}, ErrTooLarge
	}
	return Blob{Digest: sum(h), Size: n}, nil
}

func sum(h hash.Hash) string { return "sha256:" + hex.EncodeToString(h.Sum(nil)) }
