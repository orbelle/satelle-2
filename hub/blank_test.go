package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

type kindAuth map[string][2]string

func (k kindAuth) Authenticate(bearer string) (string, error) {
	p, _, _, err := k.AuthenticateKind(bearer)
	return p, err
}

func (k kindAuth) AuthenticateKind(bearer string) (string, string, *Scope, error) {
	v, ok := k[bearer]
	if !ok {
		return "", "", nil, ErrUnauthenticated
	}
	return v[0], v[1], nil, nil
}

func blankVolume(t *testing.T) (string, *factory.Factory) {
	t.Helper()
	data := t.TempDir()
	f, err := factory.InitOwned(filepath.Join(data, "authority"), "blank", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	return data, f
}

func replaceStatus(t *testing.T, h http.Handler, bearer string) (int, string) {
	t.Helper()
	req := httptest.NewRequest("POST", ReplaceBlankPath+"sha256:"+strings.Repeat("0", 64), strings.NewReader("x"))
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var rep Reply
	_ = json.NewDecoder(w.Body).Decode(&rep)
	return w.Code, rep.Error
}

func TestAC3ReplaceBlankRefusesALeaseCredentialAndAnotherPrincipal(t *testing.T) {
	data, f := blankVolume(t)
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{"owner"}}); err != nil {
		t.Fatal(err)
	}
	auth := kindAuth{"bob-lease": {"bob", KindLease}, "bob-device": {"bob", KindDevice}, "carol": {"carol", KindPerson}, "bob-file": {"bob", CredentialTokenFile}}
	h := Server{Factory: f, Auth: auth, Blank: &BlankSeed{Owner: func() (string, error) { return "bob", nil }, Volume: data, Publish: VolumePublish(data)}}
	for bearer, want := range map[string]string{"bob-lease": "lease", "bob-device": "device", "bob-file": "token-file", "carol": ErrNotBoundOwner.Error()} {
		if code, msg := replaceStatus(t, h, bearer); code != http.StatusForbidden || !strings.Contains(msg, want) {
			t.Errorf("AC3: %s = %d %q", bearer, code, msg)
		}
	}
}

func TestAC2ReplaceBlankIsNotOfferedWithoutABoundOwner(t *testing.T) {
	_, f := blankVolume(t)
	h := Server{Factory: f, Auth: kindAuth{"bob": {"bob", KindPerson}}}
	if code, _ := replaceStatus(t, h, "bob"); code != http.StatusNotFound {
		t.Fatalf("AC2: replace-blank on a hub without a bound owner = %d", code)
	}
}

func TestAC1CommandsListsOnlyOperationsTheHubServes(t *testing.T) {
	_, f := blankVolume(t)
	for _, op := range Commands {
		if op == "policy.apply" {
			continue
		}
		_, err := Command{Op: op}.Apply(*f, "bob")
		if err != nil && strings.Contains(err.Error(), "not allowed at the hub") {
			t.Errorf("AC1: %s is listed but not served", op)
		}
	}
	if _, err := (Command{Op: "event.append"}).Apply(*f, "bob"); err == nil || !strings.Contains(err.Error(), "not allowed at the hub") {
		t.Errorf("AC1: event.append: %v", err)
	}
}

func TestAC2InitOnlyNamesTheFirstEventBeyondInit(t *testing.T) {
	_, f := blankVolume(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := factory.InitOnly(s); err != nil {
		t.Fatalf("AC2: a blank ledger: %v", err)
	}
	if err := f.AddPrincipal("bob", "worker", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	err = factory.InitOnly(s)
	if err == nil || !strings.Contains(err.Error(), "event "+strconv.FormatUint(s.Sequence, 10)+" is principal.add worker") {
		t.Fatalf("AC2: %v", err)
	}
}
