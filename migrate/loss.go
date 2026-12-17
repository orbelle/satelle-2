package migrate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

var LossKinds = []string{"workflows", "queues", "skills", "scripts", "tests"}

type LostFile struct {
	Member     string `json:"member"`
	Repository string `json:"repository"`
	Kind       string `json:"kind"`
	Path       string `json:"path"`
	item       string
}

type MemberLoss struct {
	Member string         `json:"member"`
	Counts map[string]int `json:"counts"`
}

func ParseLossKinds(list string) ([]string, error) {
	var out []string
	for _, k := range strings.Split(list, ",") {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if !slices.Contains(LossKinds, k) {
			return nil, fmt.Errorf("--accept-loss names %q; the kinds are %s", k, strings.Join(LossKinds, ", "))
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out, nil
}

var scriptExtensions = []string{".sh", ".bash", ".py", ".js", ".mjs", ".cjs", ".ts", ".rb", ".pl"}

func lossKind(rel string) (string, string) {
	segs := strings.Split(rel, "/")
	base := segs[len(segs)-1]
	dirs := segs[:len(segs)-1]
	switch {
	case slices.ContainsFunc(dirs, func(d string) bool { return d == "testdata" || d == "tests" || d == "test" }),
		strings.Contains(base, "_test."), strings.Contains(base, ".test."), strings.HasPrefix(base, "test_"):
		return "tests", rel
	case slices.Contains(scriptExtensions, path.Ext(base)),
		slices.ContainsFunc(dirs, func(d string) bool { return d == "scripts" || d == "checks" || d == "bin" || d == "flow" }):
		return "scripts", rel
	case len(segs) > 1 && segs[0] == "workflows":
		return "workflows", rel
	case len(segs) > 1 && segs[0] == "queues":
		return "queues", rel
	case len(segs) > 1 && segs[0] == "skills":
		return "skills", "skills/" + strings.TrimSuffix(segs[1], ".md")
	}
	return "", ""
}

type packRecord struct {
	Pack []struct {
		File []struct {
			Path   string `toml:"path"`
			SHA256 string `toml:"sha256"`
		} `toml:"file"`
	} `toml:"pack"`
}

func packShipped(dir, base string) map[string]bool {
	out := map[string]bool{}
	data, err := showAt(dir, base, ".satelle/packs.toml")
	if err != nil {
		return out
	}
	var rec packRecord
	if toml.Unmarshal(data, &rec) != nil {
		return out
	}
	for _, p := range rec.Pack {
		for _, f := range p.File {
			out[f.Path+"\x00"+strings.ToLower(f.SHA256)] = true
		}
	}
	return out
}

func blobsAt(dir, rev string, paths []string) map[string][]byte {
	var in bytes.Buffer
	var asked []string
	for _, p := range paths {
		if strings.ContainsAny(p, "\n\r") {
			continue
		}
		asked = append(asked, p)
		fmt.Fprintf(&in, "%s:%s\n", rev, p)
	}
	out := map[string][]byte{}
	if len(asked) == 0 {
		return out
	}
	cmd := exec.Command("git", "-C", dir, "cat-file", "--batch")
	cmd.Stdin = &in
	raw, err := cmd.Output()
	if err != nil {
		return out
	}
	rd := bufio.NewReader(bytes.NewReader(raw))
	for _, p := range asked {
		header, err := rd.ReadString('\n')
		if err != nil {
			break
		}
		fields := strings.Fields(header)
		if len(fields) != 3 {
			continue
		}
		n, err := strconv.Atoi(fields[2])
		if err != nil || n < 0 {
			break
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(rd, body); err != nil {
			break
		}
		_, _ = rd.ReadByte()
		if fields[1] == "blob" {
			out[p] = body
		}
	}
	return out
}

func (r Repo) v1InitShipped(rel string, cache map[string][]byte) ([]byte, bool) {
	if body, ok := cache[rel]; ok {
		return body, body != nil
	}
	cache[rel] = nil
	if r.V1 == "" {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.V1, "init", "--print", ".satelle/"+rel)
	cmd.Dir = os.TempDir()
	cmd.Env = os.Environ()
	if r.V1Home != "" {
		cmd.Env = append(cmd.Env, "SATELLE_HOME="+r.V1Home)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	cache[rel] = out
	return out, true
}

func packRecorded(records map[string]bool, file, rel, sum string) bool {
	names := []string{strings.TrimPrefix(file, ".satelle/"), rel}
	if inSkill, ok := strings.CutPrefix(rel, "skills/"); ok {
		names = append(names, inSkill)
	}
	return slices.ContainsFunc(names, func(n string) bool { return records[n+"\x00"+sum] })
}

func (r Repo) classify(p *RepoPlan, member, dir, base string, removed []string, control bool, cache map[string][]byte) {
	type candidate struct{ owner, rel, kind, item string }
	found := map[string]candidate{}
	var paths []string
	for _, f := range removed {
		rel, ok := strings.CutPrefix(f, ".satelle/")
		if !ok {
			continue
		}
		owner := member
		if control {
			if rest, ok := strings.CutPrefix(rel, "repos/"); ok {
				if name, inner, ok := strings.Cut(rest, "/"); ok {
					owner, rel = name, inner
				}
			}
		}
		kind, item := lossKind(rel)
		if kind == "" {
			continue
		}
		found[f] = candidate{owner, rel, kind, item}
		paths = append(paths, f)
	}
	if len(paths) == 0 {
		return
	}
	records := packShipped(dir, base)
	blobs := blobsAt(dir, base, paths)
	for _, f := range paths {
		c := found[f]
		body, read := blobs[f]
		if read {
			sum := sha256.Sum256(body)
			if packRecorded(records, f, c.rel, hex.EncodeToString(sum[:])) {
				continue
			}
			if shipped, ok := r.v1InitShipped(c.rel, cache); ok && bytes.Equal(shipped, body) {
				continue
			}
		}
		p.Loss = append(p.Loss, LostFile{Member: c.owner, Repository: dir, Kind: c.kind, Path: f, item: c.item})
	}
}

func (r Repo) assess(p *RepoPlan) {
	cache := map[string][]byte{}
	r.classify(p, "self", p.Root, p.Base, p.Remove, true, cache)
	for _, mc := range p.MemberRepos {
		r.classify(p, mc.Member, mc.Checkout, mc.Base, mc.Remove, false, cache)
	}
	p.Accepted = slices.Clone(r.Accept)
	p.Losses = p.lossCounts()
	p.Refused = nil
	for _, k := range LossKinds {
		if slices.Contains(p.Accepted, k) {
			continue
		}
		for _, ml := range p.Losses {
			if ml.Counts[k] > 0 {
				p.Refused = append(p.Refused, k)
				break
			}
		}
	}
	p.NoV1 = r.V1 == "" && len(p.Loss) > 0
}

func (p *RepoPlan) lossMembers() []string {
	var order []string
	for _, m := range p.Members {
		order = append(order, m.Name)
	}
	var extra []string
	for _, l := range p.Loss {
		if !slices.Contains(order, l.Member) && !slices.Contains(extra, l.Member) {
			extra = append(extra, l.Member)
		}
	}
	slices.Sort(extra)
	return append(order, extra...)
}

func (p *RepoPlan) lossCounts() []MemberLoss {
	var out []MemberLoss
	for _, name := range p.lossMembers() {
		seen := map[string]bool{}
		counts := map[string]int{}
		for _, l := range p.Loss {
			if l.Member != name {
				continue
			}
			key := l.Repository + "\x00" + l.Kind + "\x00" + cmpOr(l.item, l.Path)
			if !seen[key] {
				seen[key] = true
				counts[l.Kind]++
			}
		}
		if len(counts) > 0 {
			out = append(out, MemberLoss{Member: name, Counts: counts})
		}
	}
	return out
}

func countsLine(c map[string]int) string {
	parts := make([]string, len(LossKinds))
	for i, k := range LossKinds {
		name := k
		if c[k] == 1 {
			name = strings.TrimSuffix(k, "s")
		}
		parts[i] = fmt.Sprintf("%d %s", c[k], name)
	}
	return strings.Join(parts, ", ")
}

func (p *RepoPlan) lostKinds() []string {
	var out []string
	for _, k := range LossKinds {
		for _, ml := range p.Losses {
			if ml.Counts[k] > 0 {
				out = append(out, k)
				break
			}
		}
	}
	return out
}

func (p *RepoPlan) refusal() *Refusal {
	if len(p.Refused) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "satelle migrate repo changed nothing, pushed nothing and opened no pull request: %s holds a 1.x process of its own (not byte-identical to any file a 1.x pack or 1.x init shipped), which migrating would remove with no Satelle 2 counterpart:\n", p.Root)
	for _, ml := range p.Losses {
		fmt.Fprintf(&b, "  %s: %s\n", ml.Member, countsLine(ml.Counts))
	}
	if p.NoV1 {
		b.WriteString("  (no Satelle 1.x binary to recognise the files 1.x init shipped, so they count as the factory's own: pass --v1-bin PATH)\n")
	}
	fmt.Fprintf(&b, "not accepted: %s\n", strings.Join(p.Refused, ", "))
	fmt.Fprintf(&b, "list them with: satelle migrate repo --plan %s\n", ShellQuote(p.Root))
	fmt.Fprintf(&b, "accept losing them with: satelle migrate repo --accept-loss %s %s", strings.Join(p.lostKinds(), ","), ShellQuote(p.Root))
	return &Refusal{Reason: b.String()}
}

func (p *RepoPlan) Refusal() error {
	if r := p.refusal(); r != nil {
		return r
	}
	return nil
}

func (p *RepoPlan) printLossSummary(w io.Writer) {
	if len(p.Losses) == 0 {
		return
	}
	fmt.Fprintln(w, "Its own 1.x process has no Satelle 2 counterpart; migrating removes these, per member:")
	for _, ml := range p.Losses {
		fmt.Fprintf(w, "  %s: %s\n", ml.Member, countsLine(ml.Counts))
	}
	if p.NoV1 {
		fmt.Fprintln(w, "  (no Satelle 1.x binary to recognise the files 1.x init shipped, so they count as the factory's own: pass --v1-bin PATH)")
	}
	if len(p.Refused) > 0 {
		fmt.Fprintf(w, "Applying is refused (exit 2, nothing changed): --accept-loss does not name %s. Each file is listed under \"%s\" below; to lose them, run: satelle migrate repo --accept-loss %s\n", strings.Join(p.Refused, ", "), lossHeading, strings.Join(p.lostKinds(), ","))
	} else {
		fmt.Fprintf(w, "--accept-loss %s accepts losing them: applying removes them and lists every file in the pull request under \"%s\".\n", strings.Join(p.Accepted, ","), lossHeading)
	}
}

func (p *RepoPlan) ApplyCommand() string {
	if len(p.Losses) == 0 || len(p.Refused) > 0 {
		return "satelle migrate repo"
	}
	return "satelle migrate repo --accept-loss " + strings.Join(p.lostKinds(), ",")
}

const lossHeading = "Removed with no Satelle 2 counterpart"

func printLossFiles(w io.Writer, loss []LostFile, members []string, repository, indent string) {
	for _, name := range members {
		var mine []LostFile
		for _, l := range loss {
			if l.Member == name && (repository == "" || l.Repository == repository) {
				mine = append(mine, l)
			}
		}
		if len(mine) == 0 {
			continue
		}
		fmt.Fprintf(w, "%s%s:\n", indent, name)
		for _, l := range mine {
			fmt.Fprintf(w, "%s  %s   (%s)\n", indent, l.Path, strings.TrimSuffix(l.Kind, "s"))
		}
	}
}
