package gate

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
)

// VerifyReviewWiring checks immutable trees, independently of the scope
// gate's mode. A reviewer must not start with a candidate's project hooks,
// settings, or machine-local runtime. Member trees can omit control wiring.
func VerifyReviewWiring(ctx context.Context, control, policy, repo, revision string) error {
	candidate, err := reviewWiring(ctx, repo, revision)
	if err != nil {
		return err
	}
	applied, err := reviewWiring(ctx, control, policy)
	if err != nil {
		return err
	}
	for path, entry := range candidate {
		if applied[path] != entry {
			return fmt.Errorf("review wiring %q differs from applied policy %s", path, policy)
		}
	}
	if repo == control && !maps.Equal(applied, candidate) {
		return errors.New("review wiring removed relative to the applied policy")
	}
	return nil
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
