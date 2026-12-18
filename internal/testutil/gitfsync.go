package testutil

import (
	"fmt"
	"os"
	"strconv"
	"testing"
)

func DisableGitFsync() error {
	n := 0
	if count := os.Getenv("GIT_CONFIG_COUNT"); count != "" {
		var err error
		if n, err = strconv.Atoi(count); err != nil || n < 0 {
			return fmt.Errorf("GIT_CONFIG_COUNT %q is not a count of configuration entries", count)
		}
	}
	for i := range n {
		if os.Getenv(fmt.Sprintf("GIT_CONFIG_KEY_%d", i)) == "core.fsync" && os.Getenv(fmt.Sprintf("GIT_CONFIG_VALUE_%d", i)) == "none" {
			return nil
		}
	}
	for k, v := range map[string]string{
		fmt.Sprintf("GIT_CONFIG_KEY_%d", n):   "core.fsync",
		fmt.Sprintf("GIT_CONFIG_VALUE_%d", n): "none",
		"GIT_CONFIG_COUNT":                    strconv.Itoa(n + 1),
	} {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

func RunWithoutGitFsync(m *testing.M) int {
	if err := DisableGitFsync(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	return m.Run()
}
