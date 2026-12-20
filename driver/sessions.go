package driver

import (
	"context"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
)

var _ = registerSweepPass(sweepPass{Name: "sessions", New: func(d *Driver) func(context.Context, sweepStep) {
	return d.sweepSessions
}})

func freshSessionDir(dirs ...string) error {
	for _, dir := range dirs {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func sessionEnded(it *factory.Item, epoch uint64) bool {
	if epoch > it.Epoch || it.Lease != nil && it.Lease.Epoch <= epoch {
		return false
	}
	if r := it.Run; r != nil && r.Epoch == epoch && r.State != factory.RunStopped {
		return false
	}
	return true
}

func (d *Driver) sweepSessions(_ context.Context, step sweepStep) {
	if !step.Primary || d.Control == "" {
		return
	}
	root := filepath.Join(d.runtime(), hook.SessionsDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		id, epoch, ok := hook.ParseSessionName(e.Name())
		if !ok || !e.IsDir() {
			continue
		}
		it := step.State.Items[id]
		if it == nil || !sessionEnded(it, epoch) {
			continue
		}
		if o, own := d.owned(id); own && o.epoch <= epoch {
			continue
		}
		if fenced := d.retireSession(id, epoch, filepath.Join(root, e.Name())); fenced {
			return
		}
	}
}

func (d *Driver) retireSession(id string, epoch uint64, dir string) (fenced bool) {
	name := hook.SessionName(id, epoch)
	log, err := os.ReadFile(filepath.Join(dir, hook.SessionLogFile))
	if err != nil && !os.IsNotExist(err) {
		d.logf("%s: session %s: its log cannot be read: %v", id, name, err)
		return false
	}
	digest, err := d.primaryLedger().PutBlob(log)
	if err != nil {
		d.logf("%s: session %s: its log cannot be stored: %v", id, name, err)
		return false
	}
	err = d.primaryLedger().RecordSessionLog(id, factory.SessionLog{Session: name, Epoch: epoch, Log: digest, Bytes: len(log)})
	if d.fencedOut(err) {
		return true
	}
	if err != nil {
		d.logf("%s: session %s: its log is not recorded: %v", id, name, err)
		return false
	}
	if err := os.RemoveAll(dir); err != nil {
		d.logf("%s: session %s: its directory cannot be removed: %v", id, name, err)
		return false
	}
	d.logf("%s: session %s ended; its log is blob %s and its directory is removed", id, name, digest)
	return false
}
