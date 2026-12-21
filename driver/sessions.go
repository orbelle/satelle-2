package driver

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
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
	now := time.Now()
	for _, e := range entries {
		if _, ok := hook.ParseScratchName(e.Name()); ok && e.IsDir() {
			d.retireScratch(filepath.Join(root, e.Name()), now)
			continue
		}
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

type sessionLogRead struct {
	data     []byte
	size     int64
	withheld string
}

func readSessionLog(path string) (sessionLogRead, error) {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return sessionLogRead{}, nil
	}
	if err != nil {
		return sessionLogRead{}, err
	}
	if !fi.Mode().IsRegular() {
		return sessionLogRead{withheld: "session.log is not a regular file (" + fi.Mode().Type().String() + "); its target is not the session's log"}, nil
	}
	if !singleLink(fi) {
		return sessionLogRead{withheld: "session.log has other hard links; its content is not only the session's log"}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return sessionLogRead{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return sessionLogRead{}, err
	}
	if !os.SameFile(fi, st) {
		return sessionLogRead{withheld: "session.log was replaced while it was read"}, nil
	}
	size := st.Size()
	if size > blobstore.MaxSize {
		if _, err := f.Seek(size-blobstore.MaxSize, io.SeekStart); err != nil {
			return sessionLogRead{}, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, blobstore.MaxSize))
	if err != nil {
		return sessionLogRead{}, err
	}
	return sessionLogRead{data: data, size: size}, nil
}

func (d *Driver) retireSession(id string, epoch uint64, dir string) (fenced bool) {
	name := hook.SessionName(id, epoch)
	read, err := readSessionLog(filepath.Join(dir, hook.SessionLogFile))
	if err != nil {
		d.logf("%s: session %s: its log cannot be read: %v", id, name, err)
		return false
	}
	if read.withheld != "" {
		d.logf("%s: session %s: its log is withheld: %s", id, name, read.withheld)
	}
	digest, err := d.primaryLedger().PutBlob(read.data)
	if err != nil {
		d.logf("%s: session %s: its log cannot be stored: %v", id, name, err)
		return false
	}
	err = d.primaryLedger().RecordSessionLog(id, factory.SessionLog{Session: name, Epoch: epoch, Log: digest, Bytes: int(read.size),
		Dropped: read.size - int64(len(read.data)), Withheld: read.withheld})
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
