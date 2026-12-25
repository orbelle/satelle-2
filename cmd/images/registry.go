package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	keptFor        = 30 * 24 * time.Hour
	dockerIndex    = "application/vnd.docker.distribution.manifest.list.v2+json"
	dockerManifest = "application/vnd.docker.distribution.manifest.v2+json"
)

var client = &http.Client{Timeout: 10 * time.Minute}

func get(ctx context.Context, address string, header http.Header) ([]byte, http.Header, error) {
	ask, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, err
	}
	ask.Header = header
	said, err := client.Do(ask)
	if err != nil {
		return nil, nil, err
	}
	defer said.Body.Close()
	body, err := io.ReadAll(said.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", address, err)
	}
	if said.StatusCode != http.StatusOK {
		return nil, said.Header, fmt.Errorf("%s answers %s", address, said.Status)
	}
	return body, nil, nil
}

type cache struct{ dir string }

func openCache(dir string) (*cache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	kept, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range kept {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > keptFor {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	return &cache{dir}, nil
}

func (c *cache) get(ctx context.Context, address, sum string, header http.Header) ([]byte, error) {
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(sum) {
		return nil, fmt.Errorf("%q is no sha256 for %s", sum, address)
	}
	kept := filepath.Join(c.dir, sum)
	if data, err := os.ReadFile(kept); err == nil && digest(data) == "sha256:"+sum {
		now := time.Now()
		return data, os.Chtimes(kept, now, now)
	}
	data, _, err := get(ctx, address, header)
	if err != nil {
		return nil, err
	}
	if got := digest(data); got != "sha256:"+sum {
		return nil, fmt.Errorf("%s has the digest %s, not sha256:%s", address, got, sum)
	}
	part, err := os.CreateTemp(c.dir, "part-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(part.Name())
	_, err = part.Write(data)
	if err := errors.Join(err, part.Close()); err != nil {
		return nil, err
	}
	return data, os.Rename(part.Name(), kept)
}

type base struct {
	files   *tree
	layer   layer
	variant string
	history []json.RawMessage
}

func readBase(ctx context.Context, c *cache, reference, arch string) (*base, error) {
	at, err := url.Parse(reference)
	if err != nil {
		return nil, err
	}
	name, tag, tagged := strings.Cut(strings.Trim(at.Path, "/"), ":")
	if !tagged {
		return nil, fmt.Errorf("the base %s names no tag", reference)
	}
	from := at.Scheme + "://" + at.Host + "/v2/" + name
	header := http.Header{"Accept": {indexType, manifestType, dockerIndex, dockerManifest}}
	first, refused, err := get(ctx, from+"/manifests/"+tag, header)
	if challenge := refused.Get("WWW-Authenticate"); err != nil && challenge != "" {
		token, failed := signIn(ctx, challenge)
		if failed != nil {
			return nil, failed
		}
		header.Set("Authorization", "Bearer "+token)
		first, _, err = get(ctx, from+"/manifests/"+tag, header)
	}
	if err != nil {
		return nil, err
	}

	var index struct {
		Manifests []struct {
			Digest   string
			Platform struct{ OS, Architecture string }
		}
	}
	if err := json.Unmarshal(first, &index); err != nil {
		return nil, fmt.Errorf("the index of %s: %w", reference, err)
	}
	var manifest struct {
		Config descriptor
		Layers []descriptor
	}
	read := func(kind, digest string, into any) ([]byte, error) {
		data, err := c.get(ctx, from+"/"+kind+"/"+digest, strings.TrimPrefix(digest, "sha256:"), header)
		if err == nil && into != nil {
			err = json.Unmarshal(data, into)
		}
		return data, err
	}
	found := false
	for _, m := range index.Manifests {
		if m.Platform.OS == "linux" && m.Platform.Architecture == arch && !found {
			found = true
			if _, err := read("manifests", m.Digest, &manifest); err != nil {
				return nil, err
			}
		}
	}
	if !found || len(manifest.Layers) != 1 {
		return nil, fmt.Errorf("%s has %d layers for linux/%s, not one", reference, len(manifest.Layers), arch)
	}
	b := &base{files: newTree()}
	var config struct {
		Variant string
		History []json.RawMessage
	}
	if _, err := read("blobs", manifest.Config.Digest, &config); err != nil {
		return nil, err
	}
	b.variant, b.history = config.Variant, config.History
	if b.layer.zipped, err = read("blobs", manifest.Layers[0].Digest, nil); err != nil {
		return nil, err
	}
	unzip, err := gzip.NewReader(bytes.NewReader(b.layer.zipped))
	if err != nil {
		return nil, fmt.Errorf("the layer of %s: %w", reference, err)
	}
	whole, err := io.ReadAll(unzip)
	if err != nil {
		return nil, fmt.Errorf("the layer of %s: %w", reference, err)
	}
	b.layer.diff = digest(whole)
	files, err := untar(bytes.NewReader(whole))
	if err != nil {
		return nil, fmt.Errorf("the layer of %s: %w", reference, err)
	}
	for _, f := range files {
		b.files.add(f)
	}
	return b, nil
}

func signIn(ctx context.Context, challenge string) (string, error) {
	named := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w+)="([^"]*)"`).FindAllStringSubmatch(challenge, -1) {
		named[m[1]] = m[2]
	}
	if !strings.HasPrefix(challenge, "Bearer ") || named["realm"] == "" {
		return "", fmt.Errorf("the registry asks for a sign-in that is not known: %s", challenge)
	}
	body, _, err := get(ctx, named["realm"]+"?"+url.Values{"service": {named["service"]}, "scope": {named["scope"]}}.Encode(), nil)
	if err != nil {
		return "", err
	}
	var said struct{ Token string }
	if err := json.Unmarshal(body, &said); err != nil || said.Token == "" {
		return "", fmt.Errorf("%s gives no token (%v)", named["realm"], err)
	}
	return said.Token, nil
}
