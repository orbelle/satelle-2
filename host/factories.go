package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/orbelle/satelle/v2/cloud/client"
)

const listFile = "list.json"

func Factories() ([]string, error) {
	dir, err := client.Folder("factories")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, listFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var roots []string
	if err := json.Unmarshal(data, &roots); err != nil {
		return nil, fmt.Errorf("%s cannot be read: remove it, and run satelle service add in each factory: %w", path, err)
	}
	return roots, nil
}

func setFactories(change func(roots []string) ([]string, error)) error {
	dir, err := client.Folder("factories")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	was, err := Factories()
	if err != nil {
		return err
	}
	now, err := change(slices.Clone(was))
	if err != nil || slices.Equal(was, now) {
		return err
	}
	data, err := json.MarshalIndent(now, "", "  ")
	if err != nil {
		return err
	}
	return replace(filepath.Join(dir, listFile), string(data)+"\n")
}

func replace(path, text string) error {
	if err := writeFile(path+".part", text); err != nil {
		return err
	}
	return os.Rename(path+".part", path)
}

func identity(root string) (string, error) {
	path := (&Factory{Root: root}).runtime("ledger.db")
	if !exists(path) {
		return "", nil
	}
	store, err := openStore(path, "ro")
	if err != nil {
		return "", err
	}
	defer store.Close()
	hash, err := store.first()
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return hash, nil
}

func elsewhere(id, root string, roots []string) (other string) {
	for _, at := range roots {
		if at == root || id == "" {
			continue
		}
		if its, err := identity(at); err == nil && its == id {
			return at
		}
	}
	return ""
}

func Give(root string) (said string, err error) {
	err = setFactories(func(roots []string) ([]string, error) {
		if slices.Contains(roots, root) {
			return roots, nil
		}
		id, err := identity(root)
		if err != nil {
			return nil, err
		}
		if other := elsewhere(id, root, roots); other != "" {
			return nil, fmt.Errorf("the service works for this factory in %s, and for each factory in one checkout: to change that, satelle service drop %s", other, other)
		}
		said = root + " is given to the service"
		if id == "" {
			said += ": nothing is applied yet, and the service works for it when something is"
		}
		return append(roots, root), nil
	})
	return said, err
}

func Drop(root string) error {
	return setFactories(func(roots []string) ([]string, error) {
		i := slices.Index(roots, root)
		if i < 0 {
			return nil, fmt.Errorf("%s was not given to the service", root)
		}
		return slices.Delete(roots, i, i+1), nil
	})
}

func given(root string) (lacks error, fix string) {
	const add = "satelle service add"
	roots, err := Factories()
	if err != nil {
		dir, unknown := client.Folder("factories")
		if unknown != nil {
			return err, givesFolder()
		}
		list := word(filepath.Join(dir, listFile))
		return err, "mv " + list + " " + list + ".old && " + add
	}
	at := slices.Index(roots, root)
	before := roots
	if at >= 0 {
		before = roots[:at]
	}
	id, _ := identity(root)
	other := elsewhere(id, root, before)
	switch {
	case other != "" && at >= 0:
		return fmt.Errorf("the service works for this factory in %s", other), "satelle service drop " + other
	case other != "":
		return fmt.Errorf("the service works for this factory in %s", other), "satelle service drop " + other + " && " + add
	case at < 0:
		return errors.New("this factory was not given to the service"), add
	}
	return nil, ""
}
