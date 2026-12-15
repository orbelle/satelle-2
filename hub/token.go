package hub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
)

// One file per digest permits independent machine credentials. Neither the
// bearer secret nor its digest is ever included in a replicated snapshot.
func tokenPath(dir, token string) string {
	return filepath.Join(dir, "tokens", fmt.Sprintf("%x", sha256.Sum256([]byte(token))))
}

func AddToken(f *factory.Factory, owner, principal string) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b[:])
	if err := f.ChangeToken(owner, factory.Token{ID: filepath.Base(tokenPath(f.Dir, token)), Principal: principal}, false); err != nil {
		return "", err
	}
	return token, nil
}
