package blob

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	region   = "auto"
	service  = "s3"
	method   = "AWS4-HMAC-SHA256"
	stamped  = "20060102T150405Z"
	patience = 10 * time.Second
	thinks   = 30 * time.Second
	nothing  = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

var ErrNotFound = errors.New("the store has no such content")

type Settings struct{ Endpoint, Bucket, KeyID, Secret string }

type Store struct {
	Settings
	at     url.URL
	client *http.Client
}

func New(s Settings) (*Store, error) {
	at, err := url.Parse(s.Endpoint)
	if err != nil || at.Host == "" {
		return nil, errors.New("the endpoint is not the address of a store")
	}
	if at.Path = "/"; net.ParseIP(at.Hostname()) != nil || at.Hostname() == "localhost" {
		at.Path += s.Bucket + "/"
	} else {
		at.Host = s.Bucket + "." + at.Host
	}
	way := http.DefaultTransport.(*http.Transport).Clone()
	way.DialContext = (&net.Dialer{Timeout: patience}).DialContext
	way.ResponseHeaderTimeout, way.DisableCompression = thinks, true
	return &Store{Settings: s, at: *at, client: &http.Client{Transport: way,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (s *Store) address(key string) string {
	at := s.at
	at.Path += key
	return at.String()
}

func (s *Store) Put(ctx context.Context, key string, size int64, sum string, content io.Reader) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodPut, s.address(key), io.NopCloser(content))
	if err != nil {
		return err
	}
	if r.ContentLength = size; size == 0 {
		r.Body = http.NoBody
	}
	answer, err := s.do(r, sum)
	if err != nil {
		return fmt.Errorf("the store took no content: %w", err)
	}
	return answer.Body.Close()
}

func (s *Store) Get(ctx context.Context, key string) (content io.ReadCloser, size int64, err error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.address(key), nil)
	if err != nil {
		return nil, 0, err
	}
	answer, err := s.do(r, nothing)
	if err != nil {
		return nil, 0, fmt.Errorf("the store gave no content: %w", err)
	}
	return answer.Body, answer.ContentLength, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.address(key), nil)
	if err != nil {
		return err
	}
	answer, err := s.do(r, nothing)
	if err != nil {
		return fmt.Errorf("the store deleted no content: %w", err)
	}
	return answer.Body.Close()
}

func (s *Store) do(r *http.Request, sum string) (*http.Response, error) {
	s.sign(r, region, sum, time.Now())
	answer, err := s.client.Do(r)
	var where *url.Error
	if errors.As(err, &where) {
		err = where.Err
	}
	if err != nil {
		return nil, err
	}
	if answer.StatusCode == http.StatusOK || answer.StatusCode == http.StatusNoContent {
		return answer, nil
	}
	answer.Body.Close()
	if answer.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	return nil, fmt.Errorf("it answers %d", answer.StatusCode)
}

func (s *Store) sign(r *http.Request, region, sum string, now time.Time) {
	at := now.UTC().Format(stamped)
	r.Header.Set("X-Amz-Content-Sha256", sum)
	r.Header.Set("X-Amz-Date", at)
	said := map[string]string{"host": r.URL.Host}
	for name, values := range r.Header {
		said[strings.ToLower(name)] = strings.Join(values, ",")
	}
	names := slices.Sorted(maps.Keys(said))
	var lines strings.Builder
	for _, name := range names {
		lines.WriteString(name + ":" + strings.TrimSpace(said[name]) + "\n")
	}
	signed := strings.Join(names, ";")
	asked := sha256.Sum256([]byte(strings.Join([]string{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, lines.String(), signed, sum}, "\n")))
	scope := strings.Join([]string{at[:8], region, service, "aws4_request"}, "/")
	key := []byte("AWS4" + s.Secret)
	for _, part := range append(strings.Split(scope, "/"), strings.Join([]string{method, at, scope, hex.EncodeToString(asked[:])}, "\n")) {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(part))
		key = mac.Sum(nil)
	}
	r.Header.Set("Authorization", method+" Credential="+s.KeyID+"/"+scope+",SignedHeaders="+signed+",Signature="+hex.EncodeToString(key))
}
