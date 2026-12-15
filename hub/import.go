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
	if err := empty(dir); err != nil {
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
		pos, err := importSeed(dir, sum, http.MaxBytesReader(w, r.Body, maxSeed))
		if err != nil {
			send(409, err.Error())
			return
		}
		ready = true
		reply.Position = pos
		send(200, "")
	}), nil
}

func empty(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && (e.Name() == "lost+found" || strings.HasPrefix(e.Name(), ".incoming-seed-")) {
			continue
		}
		return errors.New("seed requires an empty volume")
	}
	return nil
}

func importSeed(dir, sum string, body io.Reader) (Position, error) {
	var zero Position
	if err := empty(dir); err != nil {
		return zero, err
	}
	tmp, err := os.MkdirTemp(dir, ".incoming-seed-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(tmp)
	hash := sha256.New()
	stream := io.TeeReader(body, hash)
	tr := tar.NewReader(stream)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return zero, err
		}
		limit := seedLimit(h.Name)
		if h.Typeflag != tar.TypeReg || limit == 0 || h.Size > limit {
			return zero, errors.New("invalid seed entry")
		}
		path := filepath.Join(tmp, h.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return zero, err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return zero, err
		}
		digest := sha256.New()
		_, err = io.Copy(io.MultiWriter(file, digest), tr)
		if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
			return zero, err
		}
		if strings.HasPrefix(h.Name, "blobs/") && fmt.Sprintf("%x", digest.Sum(nil)) != filepath.Base(path) {
			return zero, errors.New("corrupt seed blob")
		}
	}
	if n, err := io.Copy(io.Discard, stream); err != nil || n != 0 || fmt.Sprintf("sha256:%x", hash.Sum(nil)) != sum {
		return zero, errors.New("seed digest mismatch")
	}
	state, err := factory.ReadSnapshot(tmp)
	if err != nil {
		return zero, err
	}
	if err := factory.VerifyReplica(state); err != nil {
		return zero, err
	}
	if !state.Blank {
		return zero, errors.New("not a kernel ledger")
	}
	tokens, err := os.ReadDir(filepath.Join(tmp, "tokens"))
	if err != nil {
		return zero, err
	}
	owner := false
	for _, t := range tokens {
		b, err := os.ReadFile(filepath.Join(tmp, "tokens", t.Name()))
		p, ok := state.Authority[string(b)]
		if err != nil || !ok {
			return zero, errors.New("invalid seed principal")
		}
		if p.Person && kernel.Require(state.Authority, string(b), "owner") == nil {
			owner = true
		}
	}
	if !owner {
		return zero, errors.New("no owner token in seed")
	}
	if err := os.WriteFile(filepath.Join(tmp, "lock"), nil, 0600); err != nil {
		return zero, err
	}
	for _, sub := range []string{"tokens", "blobs", "."} {
		if err := hostfs.SyncDir(filepath.Join(tmp, sub)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return zero, err
		}
	}
	if err := os.Rename(tmp, filepath.Join(dir, "authority")); err != nil {
		return zero, err
	}
	return At(state), hostfs.SyncDir(dir)
}
