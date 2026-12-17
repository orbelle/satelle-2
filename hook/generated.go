package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/orbelle/satelle/v2/policy"
)

func PolicyOrigin(p *policy.Policy) string {
	if p == nil {
		return ""
	}
	return p.Members["self"].Origin
}

func Verify(settings, manifest []byte, p *policy.Policy) error {
	m, err := parseManifest(manifest, ManifestFile)
	if err != nil {
		return err
	}
	if m == nil || m.Policy == "" {
		return fmt.Errorf("%s carries no rules generated from a policy", ManifestFile)
	}
	g, err := Render(settings, manifest, p)
	if err != nil {
		return err
	}
	if !bytes.Equal(g.Settings, settings) {
		return fmt.Errorf("%s differs from what its policy generates: %s", SettingsFile, FirstDifference(settings, g.Settings))
	}
	if !bytes.Equal(g.Manifest, manifest) {
		return fmt.Errorf("%s differs from what its policy generates: %s", ManifestFile, FirstDifference(manifest, g.Manifest))
	}
	return nil
}

func Unmanaged(settings, manifest []byte) ([]byte, error) {
	cfg, err := parseSettings(settings, SettingsFile)
	if err != nil {
		return nil, err
	}
	m, err := parseManifest(manifest, ManifestFile)
	if err != nil {
		return nil, err
	}
	if m != nil {
		removeEntries(cfg, *m)
	}
	return marshal(cfg)
}

type leaf struct{ path, value string }

func (l leaf) String() string {
	const most = 160
	if len(l.value) > most {
		return l.path + " " + l.value[:most] + "…"
	}
	return l.path + " " + l.value
}

func FirstDifference(have, want []byte) string {
	h, herr := leaves(have)
	w, werr := leaves(want)
	switch {
	case herr != nil:
		return "it is not JSON: " + herr.Error()
	case werr != nil:
		return "the generated file is not JSON: " + werr.Error()
	}
	count := func(ls []leaf) map[leaf]int {
		n := map[leaf]int{}
		for _, l := range ls {
			n[l]++
		}
		return n
	}
	hn, wn := count(h), count(w)
	for _, l := range h {
		if hn[l] > wn[l] {
			return fmt.Sprintf("it has %s, which is not generated", l)
		}
	}
	for _, l := range w {
		if wn[l] > hn[l] {
			return fmt.Sprintf("it lacks the generated %s", l)
		}
	}
	for i := range h {
		if h[i] != w[i] {
			return fmt.Sprintf("its rules are out of order at %s, generated %s", h[i], w[i])
		}
	}
	return "they differ only in layout"
}

func leaves(b []byte) ([]leaf, error) {
	var v any
	if len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, err
		}
	}
	var out []leaf
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				walk(join(path, k), x[k])
			}
		case []any:
			for _, e := range x {
				walk(path, e)
			}
		default:
			value, _ := json.Marshal(x)
			out = append(out, leaf{path, string(value)})
		}
	}
	walk("", v)
	return out, nil
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
