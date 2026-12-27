package testutil

import (
	"os"
	"regexp"
	"strings"
)

var ofWorker = regexp.MustCompile(`^(SATELLE|SATELLE_.*|GIT_CONFIG_COUNT|GIT_CONFIG_(KEY|VALUE)_[0-9]+|GIT_CEILING_DIRECTORIES|GH_CONFIG_DIR)$`)

func WithoutWorker() {
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		if ofWorker.MatchString(name) && !strings.HasPrefix(name, "SATELLE_TEST_") {
			os.Unsetenv(name)
		}
	}
}
