package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
)

const projectIgnores = `/runtime/
/hooks/
/logs/
/deployed.version
*.local.toml
.env
.env.*
*.log
*.db
*.db-*
*.sqlite
*.sqlite-*
*.sqlite3
*.sqlite3-*
`

// Discovery never crosses into the parent of a Git checkout. A nested
// repository may be unrelated, even if a factory lives above it.
func findProject(start string) (string, error) {
	physical, err := filepath.EvalSymlinks(start)
	if err != nil {
		return "", err
	}
	for dir := physical; ; dir = filepath.Dir(dir) {
		project := filepath.Join(dir, ".satelle")
		info, err := os.Lstat(project)
		if err == nil {
			if !info.IsDir() {
				return "", fmt.Errorf("%s must be a real directory", project)
			}
			return project, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return "", nil
}

func initProject(root string) error {
	existing, err := findProject(root)
	if err != nil {
		return err
	}
	if existing != "" {
		return fmt.Errorf("%s already exists; no changes made; use -server for a shared authority or -dir for an explicit local installation", existing)
	}
	project := filepath.Join(root, ".satelle")
	if err := os.Mkdir(project, 0700); err != nil {
		return err
	}
	// Keep the ignore rules in the shared directory, before writing any state.
	if err := os.WriteFile(filepath.Join(project, ".gitignore"), []byte(projectIgnores), 0644); err != nil {
		return err
	}
	_, err = factory.Init(filepath.Join(project, "runtime"))
	return err
}

func projectPaths(op string) (string, string, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	project, err := findProject(root)
	if err != nil {
		return "", "", err
	}
	if project == "" {
		return "", "", errors.New("no .satelle project found; use init, -dir or -server")
	}
	dir := filepath.Join(project, "runtime")
	if op != "diagnose" {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("no local authority at %s; use -server or specify -dir explicitly", dir)
		}
		if err != nil {
			return "", "", err
		}
		if !info.IsDir() {
			return "", "", fmt.Errorf("%s must be a real directory", dir)
		}
	}
	return dir, filepath.Join(project, "factory.json"), nil
}
