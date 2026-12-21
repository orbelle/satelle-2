package driver

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const WithheldDir = "withheld"

func withheldEnv(w kernel.Withheld, sessionDir string) []string {
	out := slices.Clone(w.Env)
	for _, v := range w.Config {
		out = append(out, v+"="+filepath.Join(sessionDir, WithheldDir, v))
	}
	return out
}

func prepareWithheld(w kernel.Withheld, sessionDir string) error {
	for _, v := range w.Config {
		dir := filepath.Join(sessionDir, WithheldDir, v)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func Withhold(w kernel.Withheld, sessionDir string) ([]string, error) {
	if err := prepareWithheld(w, sessionDir); err != nil {
		return nil, err
	}
	return withheldEnv(w, sessionDir), nil
}

func unsets(env []string) map[string]bool {
	out := map[string]bool{}
	for _, e := range env {
		if !strings.Contains(e, "=") {
			out[e] = true
		}
	}
	return out
}

func ApplyEnv(base, env []string) []string {
	drop := unsets(env)
	var out []string
	for _, e := range base {
		name, _, _ := strings.Cut(e, "=")
		if !drop[name] {
			out = append(out, e)
		}
	}
	for _, e := range env {
		if strings.Contains(e, "=") {
			out = append(out, e)
		}
	}
	return out
}

func envArgs(env []string) []string {
	var unset, set []string
	for _, e := range env {
		if strings.Contains(e, "=") {
			set = append(set, e)
		} else {
			unset = append(unset, "-u", e)
		}
	}
	return append(unset, set...)
}
