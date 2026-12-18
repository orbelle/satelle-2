package release

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const DefaultBase = "https://github.com/" + Repository + "/releases"

const BaseEnv = "SATELLE_RELEASE_BASE"

func Base() string { return strings.TrimRight(cmp.Or(os.Getenv(BaseEnv), DefaultBase), "/") }

type Source struct {
	Base string
	HTTP *http.Client
}

func NewSource() Source { return Source{Base: Base()} }

func (s Source) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return http.DefaultClient
}

func (s Source) Latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Base+"/latest", nil)
	if err != nil {
		return "", err
	}
	c := *s.client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("asking %s/latest for the latest release: %w", s.Base, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	loc := resp.Header.Get("Location")
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || loc == "" {
		return "", fmt.Errorf("%s/latest answered %s without naming the latest release", s.Base, resp.Status)
	}
	v, ok := Parse(path.Base(loc))
	if !ok || v.Dev {
		return "", fmt.Errorf("%s/latest names %q, which is not a release version vX.Y.Z", s.Base, loc)
	}
	return v.String(), nil
}

var ErrChecksum = errors.New("checksum mismatch")

var ErrNotListed = errors.New("not listed")

func (s Source) Fetch(ctx context.Context, version string, p Platform, dir, prefix string) (string, string, error) {
	return s.FetchAsset(ctx, version, Asset(p), dir, prefix)
}

func (s Source) FetchAsset(ctx context.Context, version, asset, dir, prefix string) (string, string, error) {
	url := s.Base + "/download/" + Tag(version)
	var sums strings.Builder
	if err := s.get(ctx, url+"/"+Sums, &limited{w: &sums, n: 1 << 20}); err != nil {
		return "", "", err
	}
	want := ""
	sc := bufio.NewScanner(strings.NewReader(sums.String()))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && (f[1] == asset || f[1] == "*"+asset) {
			want = f[0]
			break
		}
	}
	if want == "" {
		return "", "", fmt.Errorf("%s of %s has no entry for %s: %w", Sums, Tag(version), asset, ErrNotListed)
	}
	f, err := os.CreateTemp(dir, prefix)
	if err != nil {
		return "", "", fmt.Errorf("cannot write beside the installed file in %s: %w", dir, err)
	}
	staged := f.Name()
	h := sha256.New()
	err = s.get(ctx, url+"/"+asset, io.MultiWriter(f, h))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(staged)
		return "", "", err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != want {
		os.Remove(staged)
		return "", "", fmt.Errorf("%w for %s of %s (%s %s, downloaded %s)", ErrChecksum, asset, Tag(version), Sums, want, got)
	}
	if err := os.Chmod(staged, 0o755); err != nil {
		os.Remove(staged)
		return "", "", err
	}
	return staged, got, nil
}

type limited struct {
	w io.Writer
	n int64
}

func (l *limited) Write(p []byte) (int, error) {
	if int64(len(p)) > l.n {
		return 0, errors.New("response too large")
	}
	l.n -= int64(len(p))
	return l.w.Write(p)
}

func (s Source) get(ctx context.Context, url string, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return fmt.Errorf("download of %s failed: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download of %s failed: %s", url, resp.Status)
	}
	if _, err := io.Copy(w, resp.Body); err != nil {
		return fmt.Errorf("download of %s failed: %w", url, err)
	}
	return nil
}

const SelfTestTimeout = 30 * time.Second

func SelfTest(ctx context.Context, binary, version string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, SelfTestTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "version", "--self-test")
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if err != nil {
		return first, fmt.Errorf("self-test failed: %s version --self-test: %v (%s)", filepath.Base(binary), err, strings.TrimSpace(string(out)))
	}
	if !strings.HasPrefix(first, "satelle "+version+" ") || !strings.HasSuffix(first, " "+BuildRelease) {
		return first, fmt.Errorf("self-test failed: the new binary reports %q, not release %s", first, version)
	}
	return first, nil
}

func SelfTestLine(binary string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), SelfTestTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "version").Output()
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return first, err
}

func Replace(target, staged string) (string, error) {
	prev := target + ".prev"
	kept := ""
	if _, err := os.Lstat(target); err == nil {
		if err := os.Rename(target, prev); err != nil {
			return "", fmt.Errorf("cannot keep %s as %s: %w", target, prev, err)
		}
		kept = prev
	}
	if err := os.Rename(staged, target); err != nil {
		if kept != "" {
			_ = os.Rename(prev, target)
		}
		return "", fmt.Errorf("cannot install %s: %w", target, err)
	}
	return kept, nil
}

func Rollback(target string) error {
	prev := target + ".prev"
	fi, err := os.Stat(prev)
	if err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("there is no previous build to restore: %s is missing", prev)
	}
	aside := fmt.Sprintf("%s.rollback.%d", target, os.Getpid())
	if err := os.Rename(target, aside); err != nil {
		return fmt.Errorf("cannot move %s aside: %w", target, err)
	}
	if err := os.Rename(prev, target); err != nil {
		_ = os.Rename(aside, target)
		return fmt.Errorf("cannot restore %s: %w", prev, err)
	}
	if err := os.Rename(aside, prev); err != nil {
		return fmt.Errorf("restored %s, but the replaced build could not be kept as %s: %w", target, prev, err)
	}
	return nil
}

type Check struct {
	Base    string    `json:"base"`
	Latest  string    `json:"latest,omitempty"`
	Error   string    `json:"error,omitempty"`
	Checked time.Time `json:"checked"`
}

const (
	CheckAge  = time.Hour
	CheckWait = 2 * time.Second
)

func CacheFile() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "satelle", "latest-release.json"), nil
}

func readCheck(file, base string) Check {
	var c Check
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &c) != nil || c.Base != base {
		return Check{Base: base}
	}
	return c
}

func (s Source) Cached(ctx context.Context, network bool, now time.Time) Check {
	file, err := CacheFile()
	if err != nil {
		return Check{Base: s.Base, Error: err.Error()}
	}
	c := readCheck(file, s.Base)
	if !network || !c.Checked.IsZero() && now.Sub(c.Checked) < CheckAge && now.Sub(c.Checked) >= 0 {
		return c
	}
	latest, err := s.latestWithin(ctx, CheckWait)
	c.Checked, c.Error = now, ""
	if err != nil {
		c.Error = err.Error()
	} else {
		c.Latest = latest
	}
	s.store(file, c)
	return c
}

func (s Source) latestWithin(ctx context.Context, wait time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	type answer struct {
		latest string
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		latest, err := s.Latest(ctx)
		done <- answer{latest, err}
	}()
	select {
	case a := <-done:
		return a.latest, a.err
	case <-ctx.Done():
		return "", fmt.Errorf("asking %s/latest for the latest release: no answer within %s: %w", s.Base, wait, ctx.Err())
	}
}

func (s Source) Record(latest string, now time.Time) {
	file, err := CacheFile()
	if err != nil {
		return
	}
	s.store(file, Check{Base: s.Base, Latest: latest, Checked: now})
}

func (s Source) store(file string, c Check) {
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	if os.WriteFile(tmp, data, 0o600) != nil {
		return
	}
	if os.Rename(tmp, file) != nil {
		os.Remove(tmp)
	}
}
