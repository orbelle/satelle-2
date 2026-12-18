package policy

import (
	"embed"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Packs holds opt-in examples under packs/<name>. Each example includes a
// sample repository and agents for LoadFS; pack.toml lists the files to copy.
// Nothing in Load or Validate selects a pack implicitly.
//
//go:embed packs
var Packs embed.FS

type packManifest struct {
	Name     string
	Requires []string
}

func PackOrder(names ...string) ([]string, error) {
	var order []string
	state := map[string]int{}
	var visit func(name string) error
	visit = func(name string) error {
		switch state[name] {
		case 1:
			return fmt.Errorf("pack %s requires itself", name)
		case 2:
			return nil
		}
		state[name] = 1
		data, err := fs.ReadFile(Packs, "packs/"+name+"/pack.toml")
		if err != nil {
			return fmt.Errorf("pack %s: %w", name, err)
		}
		var m packManifest
		if err := toml.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("pack %s: %w", name, err)
		}
		for _, req := range m.Requires {
			if err := visit(req); err != nil {
				return err
			}
		}
		state[name] = 2
		order = append(order, name)
		return nil
	}
	for _, name := range names {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func PackFiles(names ...string) (map[string][]byte, error) {
	order, err := PackOrder(names...)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, name := range order {
		sub, err := fs.Sub(Packs, "packs/"+name)
		if err != nil {
			return nil, err
		}
		err = fs.WalkDir(sub, ".", func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || file == "pack.toml" {
				return err
			}
			data, err := fs.ReadFile(sub, file)
			if err != nil {
				return err
			}
			if prior, ok := out[file]; ok && path.Ext(file) == ".toml" && !strings.HasPrefix(file, "workflows/") {
				if data, err = mergeTOML(prior, data); err != nil {
					return fmt.Errorf("pack %s: %s: %w", name, file, err)
				}
			}
			out[file] = data
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func LoadPacks(names ...string) (*Policy, error) {
	files, err := PackFiles(names...)
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(files, func(name string, _ []byte) bool { return !policyFile(name) })
	return LoadFiles(files, "")
}

func mergeTOML(prior, next []byte) ([]byte, error) {
	var a, b map[string]any
	if err := toml.Unmarshal(prior, &a); err != nil {
		return nil, err
	}
	if err := toml.Unmarshal(next, &b); err != nil {
		return nil, err
	}
	mergeTables(a, b)
	return toml.Marshal(a)
}

func mergeTables(dst, src map[string]any) {
	for k, v := range src {
		if sub, ok := v.(map[string]any); ok {
			if have, ok := dst[k].(map[string]any); ok {
				mergeTables(have, sub)
				continue
			}
		}
		dst[k] = v
	}
}
