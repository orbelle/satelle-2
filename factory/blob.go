package factory

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// Blob names in events include the algorithm. On disk use the hex part alone
// (a colon is not portable). A blob is published before its referring event.
func BlobDigest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func (f *Factory) PutBlob(data []byte) (string, error) {
	sum := BlobDigest(data)
	return sum, publishOnce(filepath.Join(f.Dir, "blobs", sum[7:]), data)
}

var blobName = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func ValidBlobDigest(sum string) bool { return blobName.MatchString(sum) }

func (f *Factory) Blob(sum string) ([]byte, error) {
	if !blobName.MatchString(sum) {
		return nil, fmt.Errorf("invalid blob digest %q", sum)
	}
	data, err := os.ReadFile(filepath.Join(f.Dir, "blobs", sum[7:]))
	if err != nil {
		return nil, err
	}
	if BlobDigest(data) != sum {
		return nil, fmt.Errorf("blob %s: digest mismatch", sum)
	}
	return data, nil
}
