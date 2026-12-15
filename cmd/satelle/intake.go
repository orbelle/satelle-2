package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

// storyNew raises a story from FILE ("-" for stdin) and prints its ID. The
// actor is -actor when given, else the principal mapped to this OS user.
func storyNew(dir, project, actor, path string) error {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	st, err := factory.ParseStory(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if project != "" {
		cfg, err := readSettings(project)
		if err != nil {
			return err
		}
		if cfg != nil {
			if _, ok := cfg.Members[st.Member]; !ok {
				var known []string
				for name := range cfg.Members {
					known = append(known, name)
				}
				sort.Strings(known)
				return fmt.Errorf("%s: member %q is not declared in satelle.toml (members: %s)", path, st.Member, strings.Join(known, ", "))
			}
		}
	}
	f, err := factory.Open(dir)
	if err != nil {
		return err
	}
	f.Origin = localOrigin()
	if actor == "" {
		if actor, err = principalForOSUser(f); err != nil {
			return err
		}
	}
	r, err := f.NewStory(actor, st)
	if err != nil {
		return err
	}
	fmt.Println(r.ID)
	return nil
}

// principalForOSUser maps the OS user to the one principal declaring it.
// Locally this is attribution, not authentication (SPEC 15.4).
func principalForOSUser(f *factory.Factory) (string, error) {
	owner, err := localOwner()
	if err != nil {
		return "", err
	}
	s, err := f.Snapshot()
	if err != nil {
		return "", err
	}
	var found []string
	for name, p := range s.Authority {
		if p.OSUser == owner.OSUser {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("no principal is mapped to OS user %q; use -actor or have a person add one", owner.OSUser)
	default:
		sort.Strings(found)
		return "", errors.New("OS user " + owner.OSUser + " maps to several principals (" + strings.Join(found, ", ") + "); use -actor")
	}
}
