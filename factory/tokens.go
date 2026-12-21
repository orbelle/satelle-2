package factory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/internal/hostfs"
)

// Token files contain only a principal name. Keep their publication, grants,
// revocations and writer retirement under the same lock as ledger commands.
type Token struct {
	ID, Principal string
}

func (f *Factory) tokens() ([]Token, error) {
	dir := filepath.Join(f.Dir, "tokens")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var out []Token
	for _, e := range entries {
		if !ValidBlobDigest("sha256:"+e.Name()) || !e.Type().IsRegular() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, Token{e.Name(), string(b)})
	}
	return out, nil
}

func (f *Factory) ListTokens(actor string) (tokens []Token, err error) {
	list := func() error {
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		if f.Guard != nil {
			if err := f.Guard(s); err != nil {
				return err
			}
		}
		if err := requirePerson(s.Authority, actor, "owner", "token list"); err != nil {
			return err
		}
		tokens, err = f.tokens()
		return err
	}
	if f.Store != nil {
		return tokens, list()
	}
	return tokens, f.locked(false, list)
}

func (f *Factory) ChangeToken(actor string, token Token, revoke bool) error {
	if !ValidBlobDigest("sha256:" + token.ID) {
		return errors.New("expected the full token ID from hub token ls")
	}
	removed := "" // the principal of a token file an earlier attempt removed
	return f.update(func(s *State) error {
		token := token // a stale-head retry starts from the token asked (transact)
		if err := requirePerson(s.Authority, actor, "owner", "token change"); err != nil {
			return err
		}
		dir := filepath.Join(f.Dir, "tokens")
		path := filepath.Join(dir, token.ID)
		op := "token.add"
		if revoke {
			op = "token.rm"
			if removed == "" {
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if err := os.Remove(path); err != nil {
					return err
				}
				if err := hostfs.SyncDir(dir); err != nil {
					return err
				}
				removed = string(b)
			}
			token.Principal = removed
		} else {
			if _, ok := s.Authority[token.Principal]; !ok || strings.TrimSpace(token.Principal) == "" {
				return fmt.Errorf("unknown principal %q", token.Principal)
			}
			if err := publishOnce(path, []byte(token.Principal)); err != nil {
				return err
			}
		}
		// Record a fingerprint, never a credential or its lookup key.
		s.record(actor, op, token.Principal, "", BlobDigest([]byte(token.ID)))
		return nil
	})
}
