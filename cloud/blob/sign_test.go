package blob

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestARequestIsSignedAsTheStoreExpects(t *testing.T) {
	t.Parallel()
	s := &Store{Settings: Settings{KeyID: "AKIAIOSFODNN7EXAMPLE", Secret: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}}
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		method, path, sum, want string
		header                  map[string]string
	}{
		{http.MethodGet, "/test.txt", nothing, "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41", map[string]string{"Range": "bytes=0-9"}},
		{http.MethodPut, "/test%24file.text", "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072", "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd",
			map[string]string{"Date": "Fri, 24 May 2013 00:00:00 GMT", "X-Amz-Storage-Class": "REDUCED_REDUNDANCY"}},
	} {
		r, err := http.NewRequest(c.method, "https://examplebucket.s3.amazonaws.com"+c.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range c.header {
			r.Header.Set(name, value)
		}
		s.sign(r, "us-east-1", c.sum, at)
		if got := r.Header.Get("Authorization"); !strings.HasSuffix(got, "Signature="+c.want) {
			t.Errorf("%s %s is signed with %s", c.method, c.path, got)
		}
	}
}

func TestTheBucketIsInTheHostUnlessTheStoreIsAnAddress(t *testing.T) {
	t.Parallel()
	for endpoint, want := range map[string]string{
		"https://fly.storage.tigris.dev": "https://blobs.fly.storage.tigris.dev/7/ab",
		"http://127.0.0.1:9000":          "http://127.0.0.1:9000/blobs/7/ab",
		"http://localhost:9000":          "http://localhost:9000/blobs/7/ab",
	} {
		s, err := New(Settings{Endpoint: endpoint, Bucket: "blobs"})
		if err != nil {
			t.Fatal(err)
		}
		if got := s.address("7/ab"); got != want {
			t.Errorf("content at %s is at %s, and not at %s", endpoint, got, want)
		}
	}
}
