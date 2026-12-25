package main

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"crypto/md5"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const infoFolder = "var/lib/dpkg/info/"

type control string

func (c control) field(name string) string {
	_, value, _ := strings.Cut("\n"+string(c), "\n"+name+": ")
	value, _, _ = strings.Cut(value, "\n")
	return strings.TrimSpace(value)
}

func (c control) list(names ...string) (clauses []string) {
	for _, name := range names {
		for _, clause := range strings.Split(c.field(name), ",") {
			if clause = strings.TrimSpace(clause); clause != "" {
				clauses = append(clauses, clause)
			}
		}
	}
	return clauses
}

type pack struct {
	control
	archive string
}

type debian struct {
	base    *base
	newest  map[string]pack
	scripts []string
	keeps   func(f file) bool
	cache   *cache
}

func openDebian(ctx context.Context, all description, o options) (*debian, error) {
	c, err := openCache(o.cache)
	if err != nil {
		return nil, err
	}
	d := &debian{newest: map[string]pack{}, scripts: all.Debian.Scripts, cache: c}
	if d.base, err = readBase(ctx, c, all.Debian.Base, o.arch); err != nil {
		return nil, err
	}
	d.keeps = keptBy(d.base.files)
	keyring, ok := d.base.files.files[d.base.files.place(all.Debian.Keyring)]
	if !ok {
		return nil, fmt.Errorf("the base holds no %s", all.Debian.Keyring)
	}
	for _, suite := range all.Debian.Suites {
		if err := d.read(ctx, suite, o.arch, keyring.data); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func piped(ctx context.Context, data []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out, says bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), &out, &says
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, strings.Join(strings.Fields(says.String()), " "))
	}
	return out.Bytes(), nil
}

func (d *debian) read(ctx context.Context, line, arch string, keyring []byte) error {
	words := strings.Fields(line)
	if len(words) != 3 {
		return fmt.Errorf("the suite %q is not an address, a name and a component", line)
	}
	archive, suite, list := words[0], words[1], words[2]+"/binary-"+arch
	address := archive + "/dists/" + suite + "/"
	signed, _, err := get(ctx, address+"InRelease", nil)
	if err != nil {
		return err
	}
	keys, err := os.CreateTemp("", "keyring-")
	if err != nil {
		return err
	}
	defer os.Remove(keys.Name())
	_, err = keys.Write(keyring)
	if closed := keys.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	text, err := piped(ctx, signed, "gpgv", "--keyring", keys.Name(), "--output", "-", "-")
	if err != nil {
		return fmt.Errorf("the signature of %sInRelease is refused: %w", address, err)
	}
	release := control(text)
	if named := release.field("Codename"); named != suite {
		return fmt.Errorf("%sInRelease is of %q", address, named)
	}
	if until := release.field("Valid-Until"); until != "" {
		if end, err := time.Parse(time.RFC1123, until); err != nil || time.Now().After(end) {
			return fmt.Errorf("%sInRelease was valid until %s", address, until)
		}
	}
	named := regexp.MustCompile(`(?m)^ ([0-9a-f]{64}) +\d+ ` + regexp.QuoteMeta(list) + `/Packages\.xz$`).FindStringSubmatch(string(release))
	if named == nil {
		return fmt.Errorf("%sInRelease names no %s/Packages.xz", address, list)
	}
	packed, err := d.cache.get(ctx, address+list+"/by-hash/SHA256/"+named[1], named[1], nil)
	if err != nil {
		return err
	}
	stanzas, err := piped(ctx, packed, "xz", "-dc")
	if err != nil {
		return err
	}
	for _, stanza := range strings.Split(string(stanzas), "\n\n") {
		p := pack{control(stanza), archive}
		name := p.field("Package")
		if held, ok := d.newest[name]; name != "" && (!ok || compare(p.field("Version"), held.field("Version")) > 0) {
			d.newest[name] = p
		}
	}
	return nil
}

func stanzasOf(t *tree) (stanzas []control) {
	for _, stanza := range strings.Split(string(t.files["var/lib/dpkg/status"].data), "\n\n") {
		if stanza = strings.TrimSpace(stanza); stanza != "" {
			stanzas = append(stanzas, control(stanza+"\n"))
		}
	}
	return stanzas
}

func (d *debian) needed(held []control, wanted []string) ([]pack, error) {
	have, chosen := map[string]control{}, map[string]pack{}
	for _, c := range held {
		if c.field("Status") == "install ok installed" {
			have[c.field("Package")] = c
		}
	}
	take := func(name string) {
		chosen[name] = d.newest[name]
		have[name] = d.newest[name].control
	}
	for _, name := range wanted {
		if _, ok := d.newest[name]; !ok {
			return nil, fmt.Errorf("Debian has no package %s", name)
		}
		if _, ok := have[name]; !ok {
			take(name)
		}
	}
	for again := true; again; {
		again = false
		var unmet error
		for _, name := range slices.Sorted(maps.Keys(have)) {
			for _, clause := range have[name].list("Pre-Depends", "Depends") {
				choices, err := relations(clause)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", name, err)
				}
				if slices.ContainsFunc(choices, func(r relation) bool { return r.met(have) }) {
					continue
				}
				i := slices.IndexFunc(choices, func(r relation) bool {
					p, ok := d.newest[r.name]
					_, taken := chosen[r.name]
					return ok && !taken && r.allows(p.field("Version"))
				})
				if i < 0 {
					unmet = fmt.Errorf("%s %s needs %s, which Debian does not have", name, have[name].field("Version"), clause)
					continue
				}
				take(choices[i].name)
				again = true
			}
		}
		if !again && unmet != nil {
			return nil, unmet
		}
	}
	var packs []pack
	for _, name := range slices.Sorted(maps.Keys(chosen)) {
		packs = append(packs, chosen[name])
	}
	return packs, nil
}

func infoName(c control) string {
	if c.field("Multi-Arch") == "same" {
		return c.field("Package") + ":" + c.field("Architecture")
	}
	return c.field("Package")
}

func (d *debian) install(ctx context.Context, t *tree, wanted []string, at time.Time) error {
	held := stanzasOf(t)
	packs, err := d.needed(held, wanted)
	if err != nil {
		return err
	}
	var kept []control
	for _, c := range held {
		if !slices.ContainsFunc(packs, func(p pack) bool { return p.field("Package") == c.field("Package") }) {
			kept = append(kept, c)
			continue
		}
		list := t.files[infoFolder+infoName(c)+".list"].data
		for name := range maps.Clone(t.files) {
			if strings.HasPrefix(name, infoFolder+infoName(c)+".") {
				t.remove(name)
			}
		}
		for _, name := range strings.Split(string(list), "\n") {
			t.remove(name)
		}
	}
	for _, p := range packs {
		installed, err := d.unpack(ctx, t, p)
		if err != nil {
			return err
		}
		kept = append(kept, installed)
	}
	var status strings.Builder
	for _, c := range kept {
		status.WriteString(string(c) + "\n")
	}
	return t.rewrite("/var/lib/dpkg/status", func(string) string { return status.String() }, at)
}

func (d *debian) unpack(ctx context.Context, t *tree, p pack) (control, error) {
	name := p.field("Package") + " " + p.field("Version")
	whole, err := d.cache.get(ctx, p.archive+"/"+p.field("Filename"), p.field("SHA256"), nil)
	if err != nil {
		return "", err
	}
	about, err := member(ctx, whole, "control.tar.xz")
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	files, err := member(ctx, whole, "data.tar.xz")
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}

	var said control
	var conffiles []string
	for _, f := range about {
		short := path.Base(f.Name)
		switch short {
		case "control":
			said = control(strings.TrimSpace(string(f.data)) + "\n")
		case "conffiles":
			conffiles = strings.Fields(string(f.data))
		case "preinst", "postinst", "config":
			if !slices.Contains(d.scripts, p.field("Package")) {
				return "", fmt.Errorf("%s has the script %s, and images.toml does not name the package under scripts", name, short)
			}
		}
	}
	at := time.Time{}
	sums := map[string]string{}
	list := "/.\n"
	for _, f := range files {
		at = f.ModTime
		full := path.Clean("/" + f.Name)
		if full == "/" {
			continue
		}
		list += full + "\n"
		sums[full] = fmt.Sprintf("%x", md5.Sum(f.data))
		if d.keeps(f) {
			t.add(f)
		}
	}
	info := infoFolder + infoName(said)
	for _, f := range about {
		if short := path.Base(f.Name); f.Typeflag == tar.TypeReg && short != "control" {
			t.write(info+"."+short, f.data, f.Mode, owner{}, f.ModTime)
		}
	}
	t.write(info+".list", []byte(list), 0o644, owner{}, at)

	first, rest, _ := strings.Cut(string(said), "\n")
	text := first + "\nStatus: install ok installed\n" + rest
	if len(conffiles) > 0 {
		text += "Conffiles:\n"
		for _, conffile := range conffiles {
			text += " " + conffile + " " + sums[conffile] + "\n"
		}
	}
	return control(text), nil
}

func member(ctx context.Context, deb []byte, wanted string) ([]file, error) {
	const start, head = "!<arch>\n", 60
	left, ok := bytes.CutPrefix(deb, []byte(start))
	for ok && len(left) >= head {
		name := strings.TrimSuffix(strings.TrimSpace(string(left[:16])), "/")
		size, err := strconv.Atoi(strings.TrimSpace(string(left[48:58])))
		if err != nil || size < 0 || size > len(left)-head {
			break
		}
		if name == wanted {
			whole, err := piped(ctx, left[head:head+size], "xz", "-dc")
			if err != nil {
				return nil, err
			}
			return untar(bytes.NewReader(whole))
		}
		left = left[min(head+size+size%2, len(left)):]
	}
	return nil, fmt.Errorf("the package holds no %s", wanted)
}

type relation struct{ name, how, version string }

var relationForm = regexp.MustCompile(`^([a-z0-9][a-z0-9+.-]*)(?::[a-z0-9]+)?(?:\s*\((<<|<=|=|>=|>>)\s*([^\s)]+)\s*\))?$`)

func relations(clause string) (found []relation, err error) {
	for _, choice := range strings.Split(clause, "|") {
		m := relationForm.FindStringSubmatch(strings.TrimSpace(choice))
		if m == nil {
			return nil, fmt.Errorf("the relation %q is not understood", clause)
		}
		found = append(found, relation{m[1], m[2], m[3]})
	}
	return found, nil
}

func (r relation) allows(version string) bool {
	order := compare(version, r.version)
	switch r.how {
	case "<<":
		return order < 0
	case "<=":
		return order <= 0
	case "=":
		return order == 0
	case ">=":
		return order >= 0
	case ">>":
		return order > 0
	}
	return true
}

func (r relation) met(have map[string]control) bool {
	if c, ok := have[r.name]; ok && r.allows(c.field("Version")) {
		return true
	}
	for _, c := range have {
		for _, clause := range c.list("Provides") {
			given, err := relations(clause)
			if err == nil && given[0].name == r.name && (r.how == "" || given[0].how == "=" && r.allows(given[0].version)) {
				return true
			}
		}
	}
	return false
}

func compare(a, b string) int {
	epoch := func(version string) (int, string) {
		if before, after, ok := strings.Cut(version, ":"); ok {
			n, _ := strconv.Atoi(before)
			return n, after
		}
		return 0, version
	}
	revision := func(version string) (string, string) {
		if i := strings.LastIndex(version, "-"); i >= 0 {
			return version[:i], version[i+1:]
		}
		return version, ""
	}
	aEpoch, a := epoch(a)
	bEpoch, b := epoch(b)
	aUpstream, aRevision := revision(a)
	bUpstream, bRevision := revision(b)
	return cmp.Or(cmp.Compare(aEpoch, bEpoch), compareParts(aUpstream, bUpstream), compareParts(aRevision, bRevision))
}

func compareParts(a, b string) int {
	digit := func(s string, i int) bool { return i < len(s) && s[i] >= '0' && s[i] <= '9' }
	order := func(s string, i int) int {
		switch {
		case i >= len(s) || digit(s, i):
			return 0
		case s[i] == '~':
			return -1
		case s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z':
			return int(s[i])
		}
		return int(s[i]) + 256
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for i < len(a) && !digit(a, i) || j < len(b) && !digit(b, j) {
			if c := cmp.Compare(order(a, i), order(b, j)); c != 0 {
				return c
			}
			i, j = i+1, j+1
		}
		number := func(s string, at *int) string {
			from := *at
			for digit(s, *at) {
				*at++
			}
			return strings.TrimLeft(s[from:*at], "0")
		}
		x, y := number(a, &i), number(b, &j)
		if c := cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(x, y)); c != 0 {
			return c
		}
	}
	return 0
}

type rule struct {
	include bool
	pattern string
	matches *regexp.Regexp
}

func keptBy(t *tree) func(f file) bool {
	var rules []rule
	for _, name := range slices.Sorted(maps.Keys(t.files)) {
		if path.Dir(name) != "etc/dpkg/dpkg.cfg.d" {
			continue
		}
		for _, line := range strings.Split(string(t.files[name].data), "\n") {
			how, pattern, _ := strings.Cut(strings.Replace(strings.TrimSpace(line), "=", " ", 1), " ")
			if pattern = strings.TrimSpace(pattern); how == "path-exclude" || how == "path-include" {
				form := strings.NewReplacer(`\*`, `.*`, `\?`, `.`).Replace(regexp.QuoteMeta(pattern))
				rules = append(rules, rule{how == "path-include", pattern, regexp.MustCompile(`(?s)^` + form + `$`)})
			}
		}
	}
	return func(f file) bool {
		name, keep := path.Clean("/"+f.Name), true
		for _, r := range rules {
			if r.matches.MatchString(name) {
				keep = r.include
			}
		}
		if keep || f.Typeflag != tar.TypeDir && f.Typeflag != tar.TypeSymlink {
			return keep
		}
		return slices.ContainsFunc(rules, func(r rule) bool {
			fixed, _, _ := strings.Cut(r.pattern, "*")
			return r.include && strings.HasPrefix(name, strings.TrimRight(fixed, "/"))
		})
	}
}
