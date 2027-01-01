package factory

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	Released = "release"
	releases = "https://github.com/orbelle/satelle-2/releases"
)

var numbered = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)(-dev)?$`)

func Order(version string) (parts []int) {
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

func NewerThan(a, b string) bool { return slices.Compare(Order(a), Order(b)) > 0 }

func ReleaseBase() string { return cmp.Or(os.Getenv("SATELLE_RELEASE_BASE"), releases) }

func Download(ctx context.Context, url string, into io.Writer) error {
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
	ctx, cancel := context.WithTimeout(ctx, Answering)
	defer cancel()
	url := ReleaseBase() + "/latest/download/release.json"
	var text strings.Builder
	if err := Download(ctx, url, &text); err != nil {
		return "", err
	}
	var said struct{ Version string }
	if err := json.Unmarshal([]byte(text.String()), &said); err != nil {
		return "", fmt.Errorf("%s: %w", url, err)
	}
	version, tagged := strings.CutPrefix(said.Version, "v")
	if !tagged || Order(version) == nil {
		return "", fmt.Errorf("%s names the version %q, which is not vX.Y.Z", url, said.Version)
	}
	return version, nil
}
