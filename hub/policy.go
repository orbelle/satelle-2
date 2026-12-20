package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// The manifest is itself a blob. Its canonical JSON (sorted path keys)
// binds names, not just a bag of content hashes, to the policy.apply event.
func manifest(files map[string][]byte) ([]byte, error) {
	names := make(map[string]string, len(files))
	size := 0
	for name, b := range files {
		size += len(b)
		if size > MaxBlob || len(files) > 1024 {
			return nil, errors.New("policy exceeds 16 MiB or 1024 declarations")
		}
		names[name] = factory.BlobDigest(b)
	}
	return json.Marshal(names)
}

func (c *Client) UploadPolicy(ctx context.Context, files map[string][]byte) (string, error) {
	index, err := manifest(files)
	if err != nil {
		return "", err
	}
	for _, data := range files {
		if _, err := c.PutBlob(ctx, data); err != nil {
			return "", err
		}
	}
	return c.PutBlob(ctx, index)
}

func (h Server) uploaded(c Command) factory.PolicySource {
	return uploadedPolicy(*h.Factory, h.Checkout, c)
}

func uploadedPolicy(f factory.Factory, checkout string, c Command) factory.PolicySource {
	return func(auth kernel.Authority, branch string) (kernel.Process, string, error) {
		var zero kernel.Process
		if !commitID.MatchString(c.Revision) || c.Branch != branch {
			return zero, "", errors.New("expected a resolved commit and the control branch")
		}
		index, err := f.Blob(c.Tree)
		if err != nil {
			return zero, "", err
		}
		var names map[string]string
		if len(index) > 1<<20 || json.Unmarshal(index, &names) != nil || len(names) > 1024 {
			return zero, "", errors.New("invalid policy manifest")
		}
		files := make(map[string][]byte, len(names))
		remaining := MaxBlob
		for name, sum := range names {
			b, err := f.Blob(sum)
			if err != nil {
				return zero, "", err
			}
			remaining -= len(b)
			if remaining < 0 {
				return zero, "", errors.New("oversized policy")
			}
			files[name] = b
		}
		canonical, err := manifest(files)
		if err != nil || factory.BlobDigest(canonical) != c.Tree {
			return zero, "", errors.New("policy manifest digest mismatch")
		}
		p, err := policy.LoadFiles(files, c.Revision)
		if err != nil {
			return zero, "", err
		}
		if ds := p.Diagnose(auth); ds.HasErrors() {
			return zero, "", ds.Errors()
		}
		if cmp.Or(p.Members["self"].Main, factory.DefaultBranch) != branch {
			return zero, "", fmt.Errorf("members.self.main must match control branch %s", branch)
		}
		// Keep the independent Git check wherever a checkout actually exists.
		if checkout != "" {
			local, sha, err := policy.RevisionFiles(checkout, c.Revision)
			if err != nil {
				return zero, "", err
			}
			want, err := manifest(local)
			if err != nil || sha != c.Revision || factory.BlobDigest(want) != c.Tree ||
				!slices.Contains(policy.MainTips(checkout, branch), sha) {
				return zero, "", errors.New("uploaded policy does not match hub control branch tip")
			}
		}
		return p.Process, c.Revision, nil
	}
}
