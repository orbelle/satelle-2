package factory

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
)

const blobTimeout = time.Minute

func BlobDigest(data []byte) string { return blobstore.Digest(data) }

func (f *Factory) BlobStore() blobstore.Store {
	if f.Blobs != nil {
		return f.Blobs
	}
	return blobstore.FS{Dir: filepath.Join(f.Dir, "blobs")}
}

func (f *Factory) HoldsBlobs() (bool, error) {
	h, ok := f.BlobStore().(blobstore.Holder)
	if !ok {
		return false, fmt.Errorf("the blob store %T cannot say whether it holds blobs", f.BlobStore())
	}
	ctx, cancel := context.WithTimeout(context.Background(), blobTimeout)
	defer cancel()
	return h.HoldsAny(ctx)
}

func (f *Factory) PutBlob(data []byte) (string, error) {
	sum := BlobDigest(data)
	ctx, cancel := context.WithTimeout(context.Background(), blobTimeout)
	defer cancel()
	_, err := f.BlobStore().Put(ctx, bytes.NewReader(data), sum)
	return sum, err
}

var blobName = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func ValidBlobDigest(sum string) bool { return blobName.MatchString(sum) }

func (f *Factory) Blob(sum string) ([]byte, error) {
	if !blobName.MatchString(sum) {
		return nil, fmt.Errorf("invalid blob digest %q", sum)
	}
	ctx, cancel := context.WithTimeout(context.Background(), blobTimeout)
	defer cancel()
	r, err := f.BlobStore().Open(ctx, sum)
	if err != nil {
		return nil, fmt.Errorf("blob %s: %w", sum, err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("blob %s: %w", sum, err)
	}
	if BlobDigest(data) != sum {
		return nil, fmt.Errorf("blob %s: %w", sum, blobstore.ErrMismatch)
	}
	return data, nil
}
