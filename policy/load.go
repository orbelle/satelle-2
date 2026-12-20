// Package policy reads Satelle process declarations without opening a ledger,
// checking out a revision or running any of the declared commands.
package policy

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/pelletier/go-toml/v2"
)

type Policy struct {
	kernel.Process
	Revision string // resolved commit ID; empty for a working tree or example
}

// Validate returns a usable policy only on success. Callers applying a revision
// should pass a hub authority snapshot and record the returned Revision, never
// resolve a moving branch a second time. A nil authority is a file-only preview.
func Validate(repo, rev string, auth kernel.Authority) (*Policy, kernel.Diagnostics, error) {
	p, err := Load(repo, rev)
	if err != nil {
		return nil, nil, err
	}
	read := policyReader(repo, p.Revision)
	ds := append(p.Diagnose(auth), p.DiagnoseStartFit(read)...)
	ds = append(ds, p.DiagnoseKernelPrinciples(read)...)
	if ds.HasErrors() {
		return nil, ds, ds.Errors()
	}
	return p, ds, nil
}

func policyReader(repo, rev string) func(string) ([]byte, error) {
	if rev != "" {
		return func(name string) ([]byte, error) { return Show(repo, rev, name) }
	}
	return func(name string) ([]byte, error) {
		root, err := os.OpenRoot(filepath.Join(repo, ".satelle"))
		if err != nil {
			return nil, err
		}
		defer root.Close()
		return root.ReadFile(name)
	}
}

// Load decodes the tracked formats. An empty revision selects the working tree.
// Use Validate before relying on a policy; Load alone allows inspecting errors.
func Load(repo, rev string) (*Policy, error) {
	if rev != "" {
		return loadRevision(repo, rev)
	}
	root, err := os.OpenRoot(repo)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.OpenRoot(".satelle")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return LoadFS(dir.FS())
}

// LoadFS decodes an example or a working tree rooted at the .satelle directory.
func LoadFS(dir fs.FS) (*Policy, error) {
	var files []string
	for _, parent := range []string{".", "workflows", "kinds"} {
		entries, err := fs.ReadDir(dir, parent)
		if parent != "." && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name := path.Join(parent, e.Name())
			if constitutionFile(name) {
				if err := regularConstitution(name, e); err != nil {
					return nil, err
				}
				files = append(files, name)
				continue
			}
			if e.Type()&fs.ModeSymlink != 0 && (name == "workflows" || name == "kinds" || name == "members" || processFile(name)) {
				return nil, invalid(name, "file", "policy declarations cannot be symlinks")
			}
			if processFile(name) {
				if !e.Type().IsRegular() {
					return nil, invalid(name, "file", "expected a regular file")
				}
				files = append(files, name)
			}
		}
	}
	members, err := memberConstitutions(dir)
	if err != nil {
		return nil, err
	}
	files = append(files, members...)
	return load(files, func(name string) ([]byte, error) { return fs.ReadFile(dir, name) })
}

// memberConstitutions lists members/<member>/constitution.md under dir,
// refusing one that is a symlink or a directory, and a member directory that
// is a symlink (its constitution would come from elsewhere).
func memberConstitutions(dir fs.FS) ([]string, error) {
	members, err := fs.ReadDir(dir, "members")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, m := range members {
		if m.Type()&fs.ModeSymlink != 0 {
			return nil, notRegular(path.Join("members", m.Name(), kernel.FactoryConstitution), "under a symlinked member directory")
		}
		if !m.IsDir() {
			continue
		}
		entries, err := fs.ReadDir(dir, path.Join("members", m.Name()))
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name := path.Join("members", m.Name(), e.Name())
			if !constitutionFile(name) {
				continue
			}
			if err := regularConstitution(name, e); err != nil {
				return nil, err
			}
			files = append(files, name)
		}
	}
	return files, nil
}

// regularConstitution refuses a constitution entry that is not a regular file.
func regularConstitution(name string, e fs.DirEntry) error {
	switch {
	case e.Type()&fs.ModeSymlink != 0:
		return notRegular(name, "a symlink")
	case e.IsDir():
		return notRegular(name, "a directory")
	case !e.Type().IsRegular():
		return notRegular(name, "not a regular file")
	}
	return nil
}

// LoadFiles shares the strict decoder with Git and disk. Uploaded names are
// data, never paths to be opened on the hub.
func LoadFiles(files map[string][]byte, revision string) (*Policy, error) {
	names := slices.Sorted(maps.Keys(files))
	for _, name := range names {
		if !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") || !policyFile(name) {
			return nil, invalid(name, "file", "not a policy declaration")
		}
	}
	p, err := load(names, func(name string) ([]byte, error) { return files[name], nil })
	if err != nil {
		return nil, err
	}
	p.Revision = revision
	return p, nil
}

func processFile(name string) bool {
	switch name {
	case "satelle.toml", "agents.toml", "gates.toml", "requests.toml":
		return true
	}
	dir := path.Dir(name)
	return (dir == "workflows" || dir == "kinds") && strings.HasSuffix(name, ".toml") && !strings.HasSuffix(name, ".local.toml")
}

func load(files []string, read func(string) ([]byte, error)) (*Policy, error) {
	if !slices.Contains(files, "satelle.toml") {
		return nil, invalid("satelle.toml", "file", "missing factory declaration")
	}
	p := &Policy{}
	p.Mode = kernel.Observe
	p.Workflows = make(map[string]kernel.Flow)
	declarations := map[string]any{
		"satelle.toml":  &p.Repository,
		"agents.toml":   &p.AgentDeclarations,
		"gates.toml":    &p.GateDeclarations,
		"requests.toml": &p.RequestDeclarations,
	}
	for _, name := range files {
		b, err := read(name)
		if err != nil {
			return nil, fmt.Errorf(".satelle/%s: %w", name, err)
		}
		if constitutionFile(name) {
			if p.Constitutions == nil {
				p.Constitutions = map[string]kernel.Constitution{}
			}
			p.Constitutions[name] = ParseConstitution(name, b)
			continue
		}
		if dst, ok := declarations[name]; ok {
			if name == "agents.toml" {
				if err := agentLimitTypes(b); err != nil {
					return nil, err
				}
			}
			if err := decode(name, b, dst); err != nil {
				return nil, err
			}
			continue
		}
		if path.Dir(name) == "kinds" {
			var shape kernel.Shape
			if err := decode(name, b, &shape); err != nil {
				return nil, err
			}
			if p.Shapes == nil {
				p.Shapes = map[string]kernel.Shape{}
			}
			p.Shapes[strings.TrimSuffix(path.Base(name), ".toml")] = shape
			continue
		}
		var flow kernel.Flow
		if err := decode(name, b, &flow); err != nil {
			return nil, err
		}
		p.Workflows[strings.TrimSuffix(path.Base(name), ".toml")] = flow
	}
	return p, nil
}

func agentLimitTypes(b []byte) error {
	var raw struct{ Agents map[string]map[string]any }
	if toml.Unmarshal(b, &raw) != nil {
		return nil
	}
	for _, agent := range slices.Sorted(maps.Keys(raw.Agents)) {
		for _, key := range []string{kernel.KeyMaxArgBytes, kernel.KeyMaxPromptBytes} {
			v, ok := raw.Agents[agent][key]
			if _, whole := v.(int64); !ok || whole {
				continue
			}
			if d, bad := kernel.ByteLimitDiagnostic(agent, key, v); bad {
				return d
			}
		}
	}
	return nil
}

func decode(name string, b []byte, dst any) error {
	err := toml.NewDecoder(bytes.NewReader(b)).DisallowUnknownFields().Decode(dst)
	if err == nil {
		return nil
	}
	loc := "file"
	var de *toml.DecodeError
	if errors.As(err, &de) {
		row, col := de.Position()
		loc = fmt.Sprintf("%d:%d", row, col)
		if key := strings.Join(de.Key(), "."); key != "" {
			loc += " " + key
		}
	}
	return invalid(name, loc, err.Error())
}

func invalid(name, loc, message string) kernel.Diagnostic {
	return kernel.Diagnostic{
		Severity: kernel.SeverityError, File: ".satelle/" + name, Location: loc, Message: message,
		Consequence: "the declaration cannot be loaded", Suggestion: "provide a regular TOML file with the documented keys and types",
	}
}
