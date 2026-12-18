package gate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// VerifyReviewWiring checks immutable trees, independently of the scope
// gate's mode. A reviewer must not start with a candidate's project hooks,
// settings, or machine-local runtime.
func VerifyReviewWiring(ctx context.Context, control, policy string, c ReviewCandidate) error {
	repo, revision := c.Repo, c.Revision
	candidate, err := reviewWiring(ctx, repo, revision)
	if err != nil {
		return err
	}
	if repo != control {
		return verifyMemberWiring(ctx, c, candidate)
	}
	applied, err := reviewWiring(ctx, control, policy)
	if err != nil {
		return err
	}
	for path, entry := range candidate {
		if applied[path] == entry {
			continue
		}
		if path != hook.SettingsFile {
			return fmt.Errorf("review wiring %q differs from applied policy %s", path, policy)
		}
		if err := generatedWiring(ctx, control, policy, repo, revision); err != nil {
			return fmt.Errorf("review wiring %q differs from applied policy %s and is not the candidate's generated harness: %w", path, policy, err)
		}
	}
	for path := range applied {
		if _, ok := candidate[path]; !ok {
			return errors.New("review wiring removed relative to the applied policy")
		}
	}
	return nil
}

type ReviewCandidate struct {
	Repo, Base, Revision string
	Writer               string
	Scope                kernel.Scope
}

func verifyMemberWiring(ctx context.Context, c ReviewCandidate, candidate map[string]string) error {
	base := c.Base
	main, err := reviewWiring(ctx, c.Repo, base)
	if err != nil {
		return fmt.Errorf("the member's main at the merge base: %w", err)
	}
	for _, path := range slices.Sorted(maps.Keys(candidate)) {
		switch entry, ok := main[path]; {
		case !ok:
			return fmt.Errorf("review wiring %q is added relative to the member's main at %s", path, base)
		case entry != candidate[path]:
			return fmt.Errorf("review wiring %q differs from the member's main at %s", path, base)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(main)) {
		if _, ok := candidate[path]; ok {
			continue
		}
		if why := c.Scope.Outside(c.Writer, path); why != "" {
			return fmt.Errorf("review wiring %q is removed relative to the member's main at %s, outside the station's scope: %s", path, base, why)
		}
	}
	return nil
}

func generatedWiring(ctx context.Context, control, applied, repo, revision string) error {
	p, err := policy.Load(repo, revision)
	if err != nil {
		return fmt.Errorf("the candidate's policy: %w", err)
	}
	settings, err := blobAt(ctx, repo, revision, hook.SettingsFile)
	if err != nil {
		return err
	}
	manifest, err := blobAt(ctx, repo, revision, hook.ManifestFile)
	if err != nil {
		return err
	}
	if err := hook.Verify(settings, manifest, p); err != nil {
		return err
	}
	baseSettings, err := blobAt(ctx, control, applied, hook.SettingsFile)
	if err != nil {
		return err
	}
	baseManifest, err := blobAt(ctx, control, applied, hook.ManifestFile)
	if err != nil {
		return err
	}
	have, err := hook.Unmanaged(settings, manifest)
	if err != nil {
		return err
	}
	want, err := hook.Unmanaged(baseSettings, baseManifest)
	if err != nil {
		return fmt.Errorf("the applied revision's harness: %w", err)
	}
	if !bytes.Equal(have, want) {
		return fmt.Errorf("%s changes what Satelle does not generate: %s", hook.SettingsFile, hook.FirstDifference(have, want))
	}
	return nil
}

func blobAt(ctx context.Context, repo, rev, path string) ([]byte, error) {
	listed, err := git(ctx, repo, "ls-tree", "--full-tree", "-z", rev, "--", path)
	if err != nil {
		return nil, err
	}
	meta, _, ok := strings.Cut(strings.TrimSuffix(string(listed), "\x00"), "\t")
	if !ok {
		return nil, nil
	}
	if !strings.HasPrefix(meta, "100") {
		return nil, fmt.Errorf("non-regular review wiring: %q", path)
	}
	b, err := git(ctx, repo, "cat-file", "blob", rev+":"+path)
	if b == nil && err == nil {
		b = []byte{}
	}
	return b, err
}

func reviewWiring(ctx context.Context, repo, rev string) (map[string]string, error) {
	if !commitID.MatchString(rev) {
		return nil, errors.New("review wiring needs a full commit ID")
	}
	// Include .satelle itself so a link in place of the directory cannot
	// redirect runtime lookup. Normal process files are reviewable data.
	tree, err := git(ctx, repo, "ls-tree", "--full-tree", "-rz", rev, "--",
		".satelle", ".claude", ".claude.json", ".mcp.json", ".grok", ".pi", ".cursor",
		".cursorrules", ".agy", ".agent", ".agents", ".gemini", ".antigravity", ".codex",
		"CLAUDE.md", "AGENTS.md", "GEMINI.md", "GROK.md")
	if err != nil {
		return nil, err
	}
	entries := map[string]string{}
	for record := range strings.SplitSeq(string(tree), "\x00") {
		if record == "" {
			continue
		}
		meta, path, ok := strings.Cut(record, "\t")
		if !ok {
			return nil, errors.New("unreadable review wiring entry")
		}
		switch {
		case path == ".satelle", path == ".satelle/runtime", strings.HasPrefix(path, ".satelle/runtime/"):
			return nil, fmt.Errorf("untrusted runtime in review wiring: %q", path)
		case strings.HasPrefix(path, ".satelle/"):
			continue
		case !strings.HasPrefix(meta, "100"):
			return nil, fmt.Errorf("non-regular review wiring: %q", path)
		}
		entries[path] = meta // mode, type and blob ID
	}
	return entries, nil
}
