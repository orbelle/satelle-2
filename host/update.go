package host

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const (
	releases = "https://github.com/orbelle/satelle-2/releases"
	kept     = ".prev"
)

var errChanging = errors.New("another satelle is changing this program now, and nothing is changed")

var (
	numbered = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)(-dev)?$`)
	shipped  = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}
)

func order(version string) (parts []int) {
	m := numbered.FindStringSubmatch(version)
	if m == nil {
		return nil
	}
	for _, part := range m[1:4] {
		n, _ := strconv.Atoi(part)
		parts = append(parts, n)
	}
	if m[4] != "" {
		return append(parts, 0)
	}
	return append(parts, 1)
}

func newerThan(a, b string) bool { return slices.Compare(order(a), order(b)) > 0 }

func releaseBase() string { return cmp.Or(os.Getenv("SATELLE_RELEASE_BASE"), releases) }

func download(ctx context.Context, url string, into io.Writer) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answers %s", url, resp.Status)
	}
	if _, err := io.Copy(into, resp.Body); err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	return nil
}

func Newest(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	url := releaseBase() + "/latest/download/release.json"
	var text strings.Builder
	if err := download(ctx, url, &text); err != nil {
		return "", err
	}
	var said struct{ Version string }
	if err := json.Unmarshal([]byte(text.String()), &said); err != nil {
		return "", fmt.Errorf("%s: %w", url, err)
	}
	version, tagged := strings.CutPrefix(said.Version, "v")
	if !tagged || order(version) == nil {
		return "", fmt.Errorf("%s names the version %q, which is not vX.Y.Z", url, said.Version)
	}
	return version, nil
}

func hasRelease() error {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	if !slices.Contains(shipped, platform) {
		return fmt.Errorf("there is no release for %s, and nothing is changed", platform)
	}
	return nil
}

func Update(ctx context.Context, version string, say func(string, ...any)) error {
	if err := hasRelease(); err != nil {
		return err
	}
	newest, err := Newest(ctx)
	if err != nil {
		return fmt.Errorf("the newest release is not known, and nothing is changed: %w", err)
	}
	if !newerThan(newest, version) {
		say("nothing is newer than this satelle %s: the newest release is %s", version, newest)
		return nil
	}
	program, err := os.Executable()
	if err == nil {
		program, err = filepath.EvalSymlinks(program)
	}
	if err != nil {
		return err
	}
	letGo, err := holdProgram(program)
	if err != nil {
		return err
	}
	defer letGo()
	if err := put(ctx, program, newest, "", os.Rename); err != nil {
		return err
	}
	say("%s is now satelle %s, and the one before, %s, is kept as %s", program, newest, version, program+kept)
	say("a serve that runs goes on as the new program, and what it runs goes on with it: satelle status")
	return nil
}

func holdProgram(program string) (letGo func(), err error) {
	dir, err := os.Open(filepath.Dir(program))
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return func() {
			syscall.Flock(int(dir.Fd()), syscall.LOCK_UN)
			dir.Close()
		}, nil
	}
	dir.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		err = errChanging
	}
	return nil, fmt.Errorf("%s: %w", program, err)
}

func put(ctx context.Context, program, version, line string, place func(fresh, program string) error) error {
	fresh, err := fetchProgram(ctx, version, line, filepath.Dir(program))
	if err != nil {
		return fmt.Errorf("satelle %s is not taken, and nothing is changed: %w", version, err)
	}
	defer os.Remove(fresh)
	part := fresh + kept
	defer os.Remove(part)
	if err := os.Link(program, part); err != nil {
		return fmt.Errorf("%s cannot be kept, and nothing is changed: %w", program, err)
	}
	if err := os.Rename(part, program+kept); err != nil {
		return fmt.Errorf("%s cannot be kept, and nothing is changed: %w", program, err)
	}
	return place(fresh, program)
}

func fetchProgram(ctx context.Context, version, line, dir string) (_ string, err error) {
	from := releaseBase() + "/download/v" + version + "/"
	asset := "satelle-" + runtime.GOOS + "-" + runtime.GOARCH
	var sums strings.Builder
	if err := download(ctx, from+"SHA256SUMS", &sums); err != nil {
		return "", err
	}
	want := ""
	for line := range strings.Lines(sums.String()) {
		if words := strings.Fields(line); len(words) == 2 && strings.TrimPrefix(words[1], "*") == asset {
			want = words[0]
			break
		}
	}
	if want == "" {
		return "", fmt.Errorf("SHA256SUMS has no entry for %s", asset)
	}
	file, err := os.CreateTemp(dir, ".satelle.new-*")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			os.Remove(file.Name())
		}
	}()
	hash := sha256.New()
	err = download(ctx, from+asset, io.MultiWriter(file, hash))
	if err == nil {
		err = errors.Join(file.Chmod(0o755), file.Sync())
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != want {
		return "", fmt.Errorf("the checksum of %s is %s, and SHA256SUMS says %s", asset, got, want)
	}
	said, err := versionOf(ctx, file.Name())
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(said+" ", programName+version+" ") {
		return "", fmt.Errorf("the program of release %s says that it is %s", version, said)
	}
	if line != "" && said != line {
		return "", fmt.Errorf("the program of release %s says that it is %s, and the orchestrator runs %s", version, said, line)
	}
	return file.Name(), nil
}
