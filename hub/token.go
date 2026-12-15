package hub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/kernel"
)

// One file per digest permits independent machine credentials. Neither the
// bearer secret nor its digest is ever included in a replicated snapshot.
func tokenPath(dir, token string) string {
	return filepath.Join(dir, "tokens", fmt.Sprintf("%x", sha256.Sum256([]byte(token))))
}

func AddToken(f *factory.Factory, owner, principal string) (string, error) {
	s, err := f.Snapshot()
	if err != nil {
		return "", err
	}
	if !s.Authority[owner].Person || kernel.Require(s.Authority, owner, "owner") != nil {
		return "", errors.New("issuing a hub token requires a person with role owner")
	}
	if _, ok := s.Authority[principal]; !ok || principal == "" {
		return "", fmt.Errorf("unknown principal %q", principal)
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b[:])
	path := tokenPath(f.Dir, token)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = file.WriteString(principal)
	if err = errors.Join(err, file.Sync(), file.Close(), hostfs.SyncDir(filepath.Dir(path))); err != nil {
		return "", err
	}
	return token, nil
}
