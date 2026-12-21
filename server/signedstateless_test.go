package server_test

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/server"
)

// satelle-server keeps token files retired whether hub tokens are signed or
// opaque: setting the token keys never lets --token-files back in.
func TestSignedTokensKeepTokenFilesRetired(t *testing.T) {
	for _, keys := range []struct{ public, signing string }{{}, {"k1:AAAA", "k1:BBBB"}, {"k1:AAAA", ""}} {
		cfg := server.Config{DatabaseURL: "postgres://db/x", BlobBucket: "blobs", TokenFiles: true,
			TokenPublicKeys: keys.public, TokenSigningKey: keys.signing}
		if err := server.Stateless(cfg); err == nil || !strings.Contains(err.Error(), "token files are retired") {
			t.Errorf("keys %+v: token files were not refused: %v", keys, err)
		}
		cfg.TokenFiles = false
		if err := server.Stateless(cfg); err != nil {
			t.Errorf("keys %+v: a stateless config was refused: %v", keys, err)
		}
	}
}
