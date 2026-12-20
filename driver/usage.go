package driver

import (
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
)

func (d *Driver) sessionLog(id string, epoch uint64) string {
	return filepath.Join(hook.SessionDir(d.runtime(), id, epoch), hook.SessionLogFile)
}

func (d *Driver) sessionUsage(id string, epoch uint64) *factory.Usage {
	f, err := os.Open(d.sessionLog(id, epoch))
	if err != nil {
		return nil
	}
	defer f.Close()
	return factory.StreamUsage(f)
}
