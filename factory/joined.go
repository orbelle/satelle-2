package factory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

var ErrJoinedReplica = errors.New("joined replica: the ledger is the hub's; submit the command to the hub over /v1")

func refuseJoined(dir string) error {
	dir = filepath.Clean(dir)
	if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
		return ErrJoinedReplica
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(dir), "hub.local.toml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("hub.local.toml: %w", err)
	}
	var cfg struct{ Hub string }
	if err := toml.Unmarshal(b, &cfg); err != nil {
		return fmt.Errorf("hub.local.toml: %w", err)
	}
	if strings.TrimSpace(cfg.Hub) != "" {
		return ErrJoinedReplica
	}
	return nil
}
