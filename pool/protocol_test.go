package pool_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/pool"
)

func TestRemoteProtocolRejectsAmbiguousCommands(t *testing.T) {
	for body, ok := range map[string]bool{
		`{"Op":"submit","ID":"x"}`:                          true,
		`{"Op":"submit","ID":"x","Actor":"operator"}`:       false,
		`{"Op":"submit","ID":"x"} {"Op":"submit","ID":"y"}`: false,
	} {
		var command struct{ Op, ID string }
		req := httptest.NewRequest(http.MethodPost, "/v1/command", strings.NewReader(body))
		if err := pool.DecodeCommand(httptest.NewRecorder(), req, 0, &command); (err == nil) != ok {
			t.Fatalf("%q: %v", body, err)
		}
	}
}

// A sentinel the authority wrapped with fmt.Errorf("...: %w") survives the
// wire: errors.Is matches the remote message's suffix (sto_a87bea94 AC2/AC4).
func TestRemoteErrorMatchesWrappedSentinel(t *testing.T) {
	wrapped := pool.RemoteError{StatusCode: 409, Message: `id "sto_b1a7c301": ` + factory.ErrIDNotMinted.Error()}
	if !errors.Is(wrapped, factory.ErrIDNotMinted) {
		t.Fatal("wrapped sentinel lost across the wire")
	}
	if !errors.Is(pool.RemoteError{Message: factory.ErrIDNotMinted.Error()}, factory.ErrIDNotMinted) {
		t.Fatal("bare sentinel lost across the wire")
	}
	if errors.Is(pool.RemoteError{Message: "x" + factory.ErrIDNotMinted.Error()}, factory.ErrIDNotMinted) {
		t.Fatal("a message merely ending in the text matched")
	}
}
