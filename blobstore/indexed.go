package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
)

type Index interface {
	Record(ctx context.Context, factory string, b Blob) error
	Recorded(ctx context.Context, factory, digest string) (bool, error)
	Holds(ctx context.Context, factory string) (bool, error)
}

type IndexLister interface {
	Listed(ctx context.Context, factory string) ([]string, error)
}

var ErrNoFactory = errors.New("blob store: no factory to index blobs under yet")

type Indexed struct {
	Store   Store
	Index   Index
	Factory func() string
}

func (s Indexed) factory() (string, error) {
	if id := s.Factory(); id != "" {
		return id, nil
	}
	return "", ErrNoFactory
}

func (s Indexed) Put(ctx context.Context, body io.Reader, want string) (Blob, error) {
	id, err := s.factory()
	if err != nil {
		return Blob{}, err
	}
	b, err := s.Store.Put(ctx, body, want)
	if err != nil {
		return Blob{}, err
	}
	if err := s.Index.Record(ctx, id, b); err != nil {
		return Blob{}, fmt.Errorf("record blob %s: %w: %w", b.Digest, ErrUnavailable, err)
	}
	return b, nil
}

func (s Indexed) Open(ctx context.Context, digest string) (io.ReadCloser, error) {
	ok, err := s.Has(ctx, digest)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	return s.Store.Open(ctx, digest)
}

func (s Indexed) Has(ctx context.Context, digest string) (bool, error) {
	if err := checkDigest(digest); err != nil {
		return false, err
	}
	id, err := s.factory()
	if err != nil {
		return false, err
	}
	ok, err := s.Index.Recorded(ctx, id, digest)
	if err != nil {
		return false, fmt.Errorf("look up blob %s: %w: %w", digest, ErrUnavailable, err)
	}
	return ok, nil
}

func (s Indexed) HoldsAny(ctx context.Context) (bool, error) {
	id := s.Factory()
	if id == "" {
		return false, nil
	}
	ok, err := s.Index.Holds(ctx, id)
	if err != nil {
		return false, fmt.Errorf("look up blobs of factory %s: %w: %w", id, ErrUnavailable, err)
	}
	return ok, nil
}

func (s Indexed) Digests(ctx context.Context) ([]string, error) {
	id := s.Factory()
	if id == "" {
		return nil, nil
	}
	l, ok := s.Index.(IndexLister)
	if !ok {
		return nil, fmt.Errorf("the blob index %T cannot list the blobs of factory %s", s.Index, id)
	}
	held, err := l.Listed(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list blobs of factory %s: %w: %w", id, ErrUnavailable, err)
	}
	return held, nil
}
