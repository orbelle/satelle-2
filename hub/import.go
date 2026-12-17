package hub

import (
	"archive/tar"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/kernel"
)

// EmptyVolume is only installed on an explicitly provisioned empty mount.
// The final rename publishes the entire store, including credentials, once.
func EmptyVolume(dir, secret string, next Server) (http.Handler, error) {
	if !factory.ValidBlobDigest("sha256:" + secret) {
		return nil, errors.New("empty volume requires SATELLE_SEED_TOKEN (64 lowercase hex digits)")
	}
	if err := empty(dir, false); err != nil {
		return nil, err
	}
	next.Factory = &factory.Factory{Dir: filepath.Join(dir, "authority")}
	var mu sync.Mutex
	ready := false
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if ready {
			mu.Unlock()
			next.ServeHTTP(w, r)
			return
		}
		defer mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Satelle-Protocol", strconv.Itoa(Protocol))
		reply := Reply{Protocol: Protocol}
		send := func(status int, msg string) {
			reply.Error = msg
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(reply)
		}
		if r.Method == "GET" && r.URL.Path == InfoPath {
			reply.Info = next.info(nil, "")
			reply.Info.Features = append(reply.Info.Features, FeatureSeed)
			send(200, "")
			return
		}
		if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+secret)) != 1 {
			send(401, "invalid hub token")
			return
		}
		if r.Header.Get("Satelle-Protocol") != strconv.Itoa(Protocol) {
			send(400, "seed protocol mismatch")
			return
		}
		if r.Method == "GET" && r.URL.Path == "/v1/seed" {
			send(200, "")
			return
		}
		sum, ok := strings.CutPrefix(r.URL.Path, "/v1/seed/")
		if r.Method != "POST" || !ok || !factory.ValidBlobDigest(sum) {
			send(404, "expected a seed archive")
			return
		}
		pos, err := importSeed(dir, sum, http.MaxBytesReader(w, r.Body, maxSeed), seedRules{})
		if err != nil {
			send(409, err.Error())
			return
		}
		ready = true
		reply.Position = pos
		send(200, "")
	}), nil
}

// AuthDir is satelle-dev's sign-in store on a volume (accounts, bindings,
// grants). It is never part of a ledger or a seed, so the emptiness check of
// sign-in mode ignores it: the pending owner's sign-in writes it first.
const AuthDir = "auth"

// Empty reports whether dir is an empty hub volume that sign-in mode may
// claim: nothing but lost+found, transient .incoming-seed-* directories and
// the sign-in store auth/.
func Empty(dir string) error { return empty(dir, true) }

// empty checks an empty volume. Token-file mode (satelle hub serve) ignores
// only lost+found and .incoming-seed-*; signIn also ignores auth/.
func empty(dir string, signIn bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && (e.Name() == "lost+found" || strings.HasPrefix(e.Name(), ".incoming-seed-") || strings.HasPrefix(e.Name(), ArchivedPrefix) || signIn && e.Name() == AuthDir) {
			continue
		}
		return errors.New("seed requires an empty volume")
	}
	return nil
}

// seedRules is what an import requires of the archive. The zero value is
// token-file mode: the archive carries token files, one of them a person's
// with role owner. In sign-in mode (Owner set) the archive needs no token
// file; Owner must be a person with role owner on the seeded ledger, and a
// tokens/ entry is refused unless TokenFiles.
type seedRules struct {
	Owner      string
	TokenFiles bool
}

func (r seedRules) signIn() bool { return r.Owner != "" }

func importSeed(dir, sum string, body io.Reader, rules seedRules) (Position, error) {
	var zero Position
	if err := empty(dir, rules.signIn()); err != nil {
		return zero, err
	}
	tmp, err := os.MkdirTemp(dir, ".incoming-seed-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(tmp)
	state, err := unpackSeed(tmp, sum, body, rules)
	if err != nil {
		return zero, err
	}
	if err := publish(dir, tmp); err != nil {
		return zero, err
	}
	return At(state), nil
}

func unpackSeed(tmp, sum string, body io.Reader, rules seedRules) (*factory.State, error) {
	hash := sha256.New()
	stream := io.TeeReader(body, hash)
	tr := tar.NewReader(stream)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		limit := seedLimit(h.Name)
		if h.Typeflag != tar.TypeReg || limit == 0 || h.Size > limit {
			return nil, errors.New("invalid seed entry")
		}
		if rules.signIn() && !rules.TokenFiles && strings.HasPrefix(h.Name, "tokens/") {
			return nil, errors.New("the seed carries token files (tokens/); seed with the sign-in credential, or start satelle-dev with --token-files to import them")
		}
		path := filepath.Join(tmp, h.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		digest := sha256.New()
		_, err = io.Copy(io.MultiWriter(file, digest), tr)
		if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
			return nil, err
		}
		if strings.HasPrefix(h.Name, "blobs/") && fmt.Sprintf("%x", digest.Sum(nil)) != filepath.Base(path) {
			return nil, errors.New("corrupt seed blob")
		}
	}
	if n, err := io.Copy(io.Discard, stream); err != nil || n != 0 || fmt.Sprintf("sha256:%x", hash.Sum(nil)) != sum {
		return nil, errors.New("seed digest mismatch")
	}
	state, err := factory.ReadSnapshot(tmp)
	if err != nil {
		return nil, err
	}
	if err := factory.VerifyReplica(state); err != nil {
		return nil, err
	}
	if !state.Blank {
		return nil, errors.New("not a kernel ledger")
	}
	tokens, err := os.ReadDir(filepath.Join(tmp, "tokens"))
	if err != nil && !(rules.signIn() && errors.Is(err, os.ErrNotExist)) {
		return nil, err
	}
	owner := false
	for _, t := range tokens {
		b, err := os.ReadFile(filepath.Join(tmp, "tokens", t.Name()))
		p, ok := state.Authority[string(b)]
		if err != nil || !ok {
			return nil, errors.New("invalid seed principal")
		}
		if p.Person && kernel.Require(state.Authority, string(b), "owner") == nil {
			owner = true
		}
	}
	if rules.signIn() {
		if !isOwner(state.Authority, rules.Owner) {
			return nil, fmt.Errorf("the seeded ledger does not hold the pending owner %q as a person with role owner", rules.Owner)
		}
	} else if !owner {
		return nil, errors.New("no owner token in seed")
	}
	return state, nil
}

// isOwner reports whether principal is a person with role owner.
func isOwner(a kernel.Authority, principal string) bool {
	p, ok := a[principal]
	return ok && p.Person && kernel.Require(a, principal, "owner") == nil
}

// publish makes the prepared store tmp the volume's authority/ with one
// rename, after syncing it: only a complete store ever becomes live.
func publish(dir, tmp string) error {
	if _, err := os.Lstat(filepath.Join(tmp, "lock")); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(filepath.Join(tmp, "lock"), nil, 0600); err != nil {
			return err
		}
	}
	for _, sub := range []string{"tokens", "blobs", "."} {
		if err := hostfs.SyncDir(filepath.Join(tmp, sub)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.Rename(tmp, filepath.Join(dir, "authority")); err != nil {
		return err
	}
	return hostfs.SyncDir(dir)
}
