package driver

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
)

func (d *Driver) sessionLog(id string, epoch uint64) string {
	return filepath.Join(d.runtime(), "logs", fmt.Sprintf("%s-%d.log", id, epoch))
}

func (d *Driver) sessionUsage(id string, epoch uint64) *factory.Usage {
	f, err := os.Open(d.sessionLog(id, epoch))
	if err != nil {
		return nil
	}
	defer f.Close()
	return factory.StreamUsage(f)
}
