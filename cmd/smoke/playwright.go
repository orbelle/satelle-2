package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mxschmitt/playwright-go"

	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const (
	core = "playwright-core-1.64.1"
	node = "node-v24.21.0"

	shortEnoughForASocket = "/tmp"
)

type archive struct{ name, url, sum, from, to string }

func pinned() []archive {
	of := func(platform, sum string) []archive {
		name := node + "-linux-" + platform
		return []archive{
			{core, "https://registry.npmjs.org/playwright-core/-/" + core + ".tgz", "3af03703c967c95037454f2283f709d53ce804a4776d4219d319f5bbcc2a0185", "package/", "package/"},
			{name, "https://nodejs.org/dist/v24.21.0/" + name + ".tar.gz", sum, name + "/bin/node", "node"},
		}
	}
	return map[string][]archive{
		"linux/amd64": of("x64", "6e1db87ef58b8819e5d5402eff1536491b18edd8eb7bee5ef7897876e88dc5ff"),
		"linux/arm64": of("arm64", "724282c3b43aec998aa9527380465b45d229e021b58035f5f4f63095eabfe5d5"),
	}[runtime.GOOS+"/"+runtime.GOARCH]
}

type browser struct {
	own      string
	driver   *playwright.Playwright
	chromium playwright.Browser
}

func (c command) browser(ctx context.Context) (*browser, error) {
	program, err := browsertest.Program()
	if err != nil {
		return nil, fmt.Errorf("this test needs a Chromium: %w", err)
	}
	dir, err := c.playwright(ctx)
	if err != nil {
		return nil, fmt.Errorf("this test needs Playwright: %w", err)
	}
	driver, err := playwright.Run(quiet(dir))
	if err != nil {
		return nil, fmt.Errorf("this test needs Playwright: %w", plain(err))
	}
	own, err := os.MkdirTemp(shortEnoughForASocket, "smoke-")
	if err != nil {
		driver.Stop()
		return nil, fmt.Errorf("this test needs a Chromium: it has no folder: %w", err)
	}
	env := map[string]string{}
	for _, set := range os.Environ() {
		name, value, _ := strings.Cut(set, "=")
		env[name] = value
	}
	env["TMPDIR"] = own
	chromium, err := driver.Chromium.Launch(playwright.BrowserTypeLaunchOptions{ExecutablePath: playwright.String(program), ChromiumSandbox: playwright.Bool(false), Env: env})
	if err != nil {
		driver.Stop()
		os.RemoveAll(own)
		return nil, fmt.Errorf("this test needs a Chromium: %s does not start: %w", program, plain(err))
	}
	return &browser{own, driver, chromium}, nil
}

func (b *browser) close() {
	b.chromium.Close()
	b.driver.Stop()
	os.RemoveAll(b.own)
}

func quiet(dir string) *playwright.RunOptions {
	return &playwright.RunOptions{DriverDirectory: dir, SkipInstallBrowsers: true, Stdout: io.Discard, Stderr: io.Discard, Logger: slog.New(slog.DiscardHandler)}
}

func (c command) playwright(ctx context.Context) (dir string, err error) {
	if len(c.archives) == 0 {
		return "", fmt.Errorf("none is pinned for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	if c.cache == "" {
		return "", errors.New("there is no folder of the user for what is kept")
	}
	kept, name := filepath.Join(c.cache, "satelle-test"), "playwright"
	for _, a := range c.archives {
		name += "-" + a.name + "-" + a.sum[:8]
	}
	dir = filepath.Join(kept, name)
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}
	if err := os.MkdirAll(kept, 0o755); err != nil {
		return "", err
	}
	fresh, err := os.MkdirTemp(kept, "fresh-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(fresh)
	for _, a := range c.archives {
		if err := a.unpack(ctx, fresh); err != nil {
			return "", err
		}
	}
	driver, err := playwright.NewDriver(quiet(fresh))
	if err != nil {
		return "", err
	}
	if err := driver.DownloadDriver(); err != nil {
		return "", err
	}
	if err := os.Rename(fresh, dir); err != nil {
		if _, there := os.Stat(dir); there != nil {
			return "", err
		}
	}
	return dir, nil
}

func (a archive) unpack(ctx context.Context, into string) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return err
	}
	answer, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answers %d", a.url, answer.StatusCode)
	}
	data, err := io.ReadAll(answer.Body)
	if err != nil {
		return fmt.Errorf("%s: %w", a.url, err)
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != a.sum {
		return fmt.Errorf("%s has the checksum %x, and not %s", a.url, sum, a.sum)
	}
	unpacked, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(into)
	if err != nil {
		return err
	}
	defer root.Close()
	for files := tar.NewReader(unpacked); ; {
		file, err := files.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		rest, wanted := strings.CutPrefix(file.Name, a.from)
		if !wanted || file.Typeflag != tar.TypeReg {
			continue
		}
		name := a.to + rest
		if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		to, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, file.FileInfo().Mode().Perm()|0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(to, files); err != nil {
			to.Close()
			return err
		}
		if err := to.Close(); err != nil {
			return err
		}
	}
}
