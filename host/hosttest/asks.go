package hosttest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const OtherKey = "key-of-north-1"

type North struct {
	*httptest.Server
	mu     sync.Mutex
	Key    string
	Status int
	Fault  string
	Wait   int
	Loses  bool
	Became cloud.Became
	posts  []cloud.Post
	reads  int
}

func (o *North) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	answers := func(status int, v any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	asks := r.Method == http.MethodPost
	if asks {
		var p cloud.Post
		json.NewDecoder(r.Body).Decode(&p)
		o.posts = append(o.posts, p)
	} else {
		o.reads++
	}
	switch {
	case o.Loses:
		panic(http.ErrAbortHandler)
	case r.Header.Get("Authorization") != "Bearer "+o.Key:
		answers(http.StatusUnauthorized, cloud.Posted{Fault: "this is not the key of a service"})
	case o.Status != 0:
		if o.Wait != 0 {
			w.Header().Set("Retry-After", strconv.Itoa(o.Wait))
		}
		answers(o.Status, cloud.Posted{Request: "sto_notice", Fault: o.Fault, Wait: o.Wait})
	case asks:
		answers(http.StatusOK, cloud.Posted{Request: "sto_there"})
	default:
		answers(http.StatusOK, o.Became)
	}
}

func (o *North) Set(change func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	change()
}

func (o *North) Got() (posts []cloud.Post, reads int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append(posts, o.posts...), o.reads
}

func (w *Trial) Names(o *North) (key string) {
	w.T.Helper()
	key = filepath.Join(w.T.TempDir(), "key")
	Write(w.T, key, OtherKey+"\n")
	w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\n[secrets.NORTH]\ncommand = \"north\"\n[factories.north]\naddress = \""+o.URL+"\"\nsecret = \"NORTH\"\n")
	script := filepath.Join(w.Root, factory.Folder, "scripts/north")
	Write(w.T, script, "#!/bin/sh\ncat '"+key+"'\n")
	Must(w.T, os.Chmod(script, 0o755))
	Git(w.T, w.Root, "add", "--all")
	Git(w.T, w.Root, "commit", "--quiet", "-m", "Name another factory")
	return key
}

func (w *Trial) AsksNorth(text string) uint64 {
	w.T.Helper()
	n, err := w.AskFactory(w.T.Context(), "north", text, Writer)
	Must(w.T, err)
	return n
}

func (w *Trial) OnlyAsk() engine.Asked {
	w.T.Helper()
	s, err := w.Status(w.T.Context())
	Must(w.T, err)
	if len(s.Asks) != 1 {
		w.T.Fatalf("status lists %d questions and not one: %+v", len(s.Asks), s.Asks)
	}
	return s.Asks[0]
}

func NewNorth(t *testing.T) *North {
	t.Helper()
	o := &North{Key: OtherKey, Became: cloud.Became{State: "open"}}
	o.Server = httptest.NewServer(o)
	t.Cleanup(o.Close)
	return o
}
