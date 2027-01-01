package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/host/factory"
)

const kept = ".prev"

var errChanging = errors.New("another satelle is changing this program now, and nothing is changed")

var shipped = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}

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
	newest, err := factory.Newest(ctx)
	if err != nil {
		return fmt.Errorf("the newest release is not known, and nothing is changed: %w", err)
	}
	if !factory.NewerThan(newest, version) {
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
	letGo, err := HoldProgram(program)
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

func HoldProgram(program string) (letGo func(), err error) {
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
	from := factory.ReleaseBase() + "/download/v" + version + "/"
	asset := "satelle-" + runtime.GOOS + "-" + runtime.GOARCH
	var sums strings.Builder
	if err := factory.Download(ctx, from+"SHA256SUMS", &sums); err != nil {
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
	err = factory.Download(ctx, from+asset, io.MultiWriter(file, hash))
	if err == nil {
		err = errors.Join(file.Chmod(0o755), file.Sync())
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != want {
		return "", fmt.Errorf("the checksum of %s is %s, and SHA256SUMS says %s", asset, got, want)
	}
	said, err := factory.VersionOf(ctx, file.Name())
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(said+" ", factory.ProgramName+version+" ") {
		return "", fmt.Errorf("the program of release %s says that it is %s", version, said)
	}
	if line != "" && said != line {
		return "", fmt.Errorf("the program of release %s says that it is %s, and the lead runs %s", version, said, line)
	}
	return file.Name(), nil
}
