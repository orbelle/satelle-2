package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

type description struct {
	Debian struct {
		Base    string   `toml:"base"`
		Keyring string   `toml:"keyring"`
		Suites  []string `toml:"suites"`
		Scripts []string `toml:"scripts"`
	} `toml:"debian"`
	Images map[string]image `toml:"images"`
}

type image struct {
	Packages     []string          `toml:"packages"`
	Alternatives map[string]string `toml:"alternatives"`
	Files        map[string]string `toml:"files"`
	Folders      map[string]string `toml:"folders"`
	Roots        string            `toml:"roots"`
	Account      *account          `toml:"account"`
	Program      struct {
		Path  string `toml:"path"`
		Owner string `toml:"owner"`
	} `toml:"program"`
	User        string            `toml:"user"`
	Folder      string            `toml:"folder"`
	Environment []string          `toml:"environment"`
	Ports       []string          `toml:"ports"`
	Entrypoint  []string          `toml:"entrypoint"`
	Command     []string          `toml:"command"`
	Labels      map[string]string `toml:"labels"`
}

type account struct {
	Name  string `toml:"name"`
	ID    int    `toml:"id"`
	Home  string `toml:"home"`
	Shell string `toml:"shell"`
}

type options struct {
	description, programs, commit, version, arch, out, cache string
	created                                                  time.Time
	kinds                                                    []string
}

func main() {
	o := options{description: "images.toml"}
	created := flag.String("created", "", "the time of the commit, as RFC 3339")
	flag.StringVar(&o.programs, "programs", "", "the folder with the programs of the images")
	flag.StringVar(&o.commit, "commit", "", "the commit that the images are named after")
	flag.StringVar(&o.version, "version", "", "the version that the images are labelled with")
	flag.StringVar(&o.arch, "arch", runtime.GOARCH, "the architecture of the images")
	flag.StringVar(&o.out, "out", "", "the folder for the archives")
	flag.Parse()
	o.kinds = flag.Args()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := func() (err error) {
		if o.created, err = time.Parse(time.RFC3339, *created); err != nil {
			return fmt.Errorf("-created: %w", err)
		}
		caches, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		o.cache = filepath.Join(caches, "satelle-2-images")
		return build(ctx, o)
	}()
	if err != nil {
		fmt.Fprintln(os.Stderr, "images:", err)
		os.Exit(1)
	}
}

func build(ctx context.Context, o options) error {
	file, err := os.Open(o.description)
	if err != nil {
		return err
	}
	defer file.Close()
	var all description
	if err := toml.NewDecoder(file).DisallowUnknownFields().Decode(&all); err != nil {
		return fmt.Errorf("%s: %w", o.description, err)
	}
	d, err := openDebian(ctx, all, o)
	if err != nil {
		return err
	}
	archives := map[string][]byte{}
	for _, kind := range o.kinds {
		described, ok := all.Images[kind]
		if !ok {
			return fmt.Errorf("%s describes no image %q", o.description, kind)
		}
		archive, err := d.image(ctx, kind, described, o)
		if err != nil {
			return fmt.Errorf("the image %s: %w", kind, err)
		}
		archives["satelle-2-"+kind+"-"+o.commit+".oci.tar"] = archive
	}
	for name, archive := range archives {
		if err := os.WriteFile(filepath.Join(o.out, name), archive, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (d *debian) image(ctx context.Context, kind string, i image, o options) ([]byte, error) {
	made := assembled{arch: o.arch}
	t := newTree()
	if len(i.Packages) > 0 {
		t = d.base.files.copied()
		made.variant, made.history = d.base.variant, d.base.history
		made.layers = append(made.layers, d.base.layer)
		if err := d.install(ctx, t, i.Packages, o.created); err != nil {
			return nil, err
		}
		if err := trustRoots(t, o.created); err != nil {
			return nil, err
		}
	}
	if i.Roots != "" {
		bundle, err := d.roots(ctx)
		if err != nil {
			return nil, err
		}
		t.write(i.Roots, bundle, 0o644, owner{}, o.created)
	}
	for name, to := range i.Alternatives {
		t.link("/etc/alternatives/"+name, "/usr/bin/"+to, o.created)
		t.link("/usr/bin/"+name, "/etc/alternatives/"+name, o.created)
	}
	for name, text := range i.Files {
		t.write(name, []byte(text), 0o644, owner{}, o.created)
	}
	for name, said := range i.Folders {
		var mode int64
		if _, err := fmt.Sscanf(said, "%o", &mode); err != nil {
			return nil, fmt.Errorf("the mode %q of %s: %w", said, name, err)
		}
		t.folder(name, mode, owner{}, o.created)
	}
	if i.Account != nil {
		if err := t.enter(*i.Account, o.created); err != nil {
			return nil, err
		}
	}
	if err := made.add(t, "the content of images.toml for "+kind, o.created); err != nil {
		return nil, err
	}

	program, err := os.ReadFile(filepath.Join(o.programs, filepath.Base(i.Program.Path)))
	if err != nil {
		return nil, err
	}
	var by owner
	if _, err := fmt.Sscanf(i.Program.Owner, "%d:%d", &by.uid, &by.gid); err != nil {
		return nil, fmt.Errorf("the owner %q of %s: %w", i.Program.Owner, i.Program.Path, err)
	}
	t.write(i.Program.Path, program, 0o755, by, o.created)
	if err := made.add(t, "the program "+i.Program.Path, o.created); err != nil {
		return nil, err
	}

	labels := map[string]string{}
	for name, value := range i.Labels {
		labels[name] = strings.NewReplacer("{commit}", o.commit, "{version}", o.version).Replace(value)
	}
	ports := map[string]struct{}{}
	for _, port := range i.Ports {
		ports[port] = struct{}{}
	}
	return made.archive("satelle-2-"+kind, o.commit, o.created, settings{User: i.User, ExposedPorts: ports, Env: i.Environment,
		Entrypoint: i.Entrypoint, Cmd: i.Command, WorkingDir: i.Folder, Labels: labels})
}
