package main

import (
	"archive/zip"
	"crypto/sha256"
	"debug/buildinfo"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/release"
)

func main() {
	server := flag.Bool("server", false, "include the hub hosting guide")
	rel := flag.Bool("release", false, "build the release assets (raw binaries, the upgrade guard per platform, install.sh, SHA256SUMS) into -out, after checking .version and its tag")
	out := flag.String("out", "dist-release", "output directory of -release")
	only := flag.String("only", "", "with -release, build only this GOOS/GOARCH (a local check; the workflow builds every platform)")
	ver := flag.Bool("version", false, "print the version this checkout builds as: MAJOR.MINOR.N on main, MAJOR.MINOR.N-dev off it")
	commands := flag.Bool("commands", false, "print the hub command set this checkout builds, which the release checks the deployed server reports")
	assets := flag.Bool("assets", false, "print the name of each CLI release asset, one per line: the binary and upgrade guard per platform, install.sh and SHA256SUMS")
	mainRef := flag.String("main", "", "the ref of main the version counts on (default refs/remotes/origin/main, else refs/heads/main)")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	var err error
	if *commands {
		fmt.Println(hub.CommandSet)
		return
	}
	if *assets {
		fmt.Println(strings.Join(release.Assets(), "\n"))
		return
	}
	if *ver {
		fmt.Println(buildVersion(".", *mainRef))
		return
	}
	if *rel {
		var tag string
		tag, err = buildRelease(releaseOptions{Root: ".", Out: *out, Only: *only, Main: *mainRef})
		if err == nil {
			fmt.Println(tag)
		}
	} else {
		err = run(*server)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type product struct {
	binary, output, guide string
}

func target(server bool) product {
	if server {
		return product{"satelle", "dist-server", "docs/HOSTING.md"}
	}
	return product{"satelle", "dist", "docs/PLATFORMS.md"}
}

func run(server bool) error {
	p := target(server)
	if err := os.MkdirAll(p.output, 0755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(p.output, "build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var sums strings.Builder
	var names []string
	for _, platform := range []string{"linux", "darwin", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			name := p.binary + "-" + platform + "-" + arch + ".zip"
			fmt.Println("Building", name)
			cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", dir, "./cmd/"+p.binary)
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+platform, "GOARCH="+arch)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return err
			}
			paths := p.files(dir, platform)
			if err := verify(paths[0], p.binary, platform, arch); err != nil {
				return err
			}
			file, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				return err
			}
			hash := sha256.New()
			err = pack(io.MultiWriter(file, hash), paths)
			if err := errors.Join(err, file.Close()); err != nil {
				return err
			}
			fmt.Fprintf(&sums, "%x  %s\n", hash.Sum(nil), name)
			names = append(names, name)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0644); err != nil {
		return err
	}
	for _, name := range append(names, "SHA256SUMS") {
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(p.output, name)); err != nil {
			return err
		}
	}
	return nil
}

func (p product) files(dir, platform string) []string {
	bin := p.binary
	if platform == "windows" {
		bin += ".exe"
	}
	return []string{filepath.Join(dir, bin), "LICENSE", "THIRD_PARTY_NOTICES", p.guide}
}

func verify(path, binary, platform, arch string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return err
	}
	if info.Path != "github.com/orbelle/satelle/v2/cmd/"+binary {
		return fmt.Errorf("unexpected command for %s: %s", binary, info.Path)
	}
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["GOOS"] != platform || settings["GOARCH"] != arch || settings["CGO_ENABLED"] != "0" {
		return fmt.Errorf("unexpected build settings for %s: %v", path, settings)
	}
	return nil
}

func pack(out io.Writer, paths []string) error {
	z := zip.NewWriter(out)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		header := zip.FileHeader{Name: filepath.Base(path), Method: zip.Deflate}
		header.SetMode(0644)
		if strings.HasPrefix(header.Name, "satelle") {
			header.SetMode(0755)
		}
		entry, err := z.CreateHeader(&header)
		if err != nil {
			return err
		}
		if _, err := entry.Write(data); err != nil {
			return err
		}
	}
	return z.Close()
}
