package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
)

const (
	restoreDir     = ".runtime-restore"
	unseededJoined = "unseeded-replica"
)

func seedBackup(f *factory.Factory, project string) (string, error) {
	runtime, err := filepath.Abs(f.Dir)
	if err != nil {
		return "", err
	}
	if project != "" {
		if err := ignoredBackup(project); err != nil {
			return "", fmt.Errorf("%w: add /%s/ to .satelle/.gitignore", err, backupDir)
		}
	}
	return filepath.Join(filepath.Dir(runtime), backupDir), nil
}

func printBackup(w io.Writer, path string, out hub.Seeding) {
	if out.Backup.Head.Seq == 0 {
		return
	}
	fmt.Fprintf(w, "backup %s at %d %s\n", path, out.Backup.Head.Seq, out.Backup.Head.Hash)
}

func unseedRestore(ctx context.Context, w io.Writer, g globals) error {
	runtime, err := runtimeDir(g)
	if err != nil {
		return err
	}
	if runtime, err = filepath.Abs(runtime); err != nil {
		return err
	}
	project := filepath.Dir(runtime)
	backup := filepath.Join(project, backupDir)
	bs, err := factory.ReadSnapshot(backup)
	if err != nil {
		return refused(fmt.Errorf("no backup to restore at %s: %w", backup, err))
	}
	if err := factory.VerifyReplica(bs); err != nil {
		return refused(fmt.Errorf("the backup at %s does not verify: %w", backup, err))
	}
	seeded := hub.At(bs)
	restore := filepath.Join(project, restoreDir)
	if _, err := os.Lstat(filepath.Join(restore, unseededJoined)); err != nil {
		host, err := os.Hostname()
		if err != nil || host == "" {
			return fmt.Errorf("cannot name this host for hub.retired: %v", err)
		}
		if err := retireAtHub(ctx, runtime, seeded, host); err != nil {
			return refused(fmt.Errorf("%w; nothing local changed", err))
		}
		fmt.Fprintf(w, "the hub retired %s (%s naming host %s): it refuses every later command\n", seeded.Hub, factory.OpHubRetired, host)
	}
	if err := restoreWriter(project, runtime, backup, seeded); err != nil {
		return fmt.Errorf("the hub retired the factory, but restoring the local writer stopped (run satelle hub unseed --restore again): %w", err)
	}
	fmt.Fprintf(w, "restored the local writer from %s at %d %s; hub.local.toml removed; the joined replica is kept at %s\n",
		backup, seeded.Head.Seq, seeded.Head.Hash, filepath.Join(runtime, unseededJoined))
	return nil
}

func retireAtHub(ctx context.Context, runtime string, seeded hub.Position, host string) error {
	client, _, err := replica.Client(runtime)
	if err != nil {
		return err
	}
	rep, err := client.Snapshot(ctx)
	if err != nil {
		return err
	}
	if err := factory.VerifyReplica(rep.State); err != nil {
		return fmt.Errorf("the hub's ledger does not verify: %w", err)
	}
	if rep.State.HubID != seeded.Hub {
		return fmt.Errorf("the hub holds %s, the backup %s", rep.State.HubID, seeded.Hub)
	}
	if r, ok := factory.HostedRetired(rep.State); ok {
		switch {
		case r.Seq != seeded.Head.Seq || r.Hash != seeded.Head.Hash:
			return fmt.Errorf("the hub retired the factory from %d %s, not the backup's head %d %s", r.Seq, r.Hash, seeded.Head.Seq, seeded.Head.Hash)
		case r.Host != host:
			return fmt.Errorf("the hub retired the factory to host %s, not this host %s: only that host restores its writer", r.Host, host)
		}
		return nil
	}
	_, err = client.Retire(ctx, seeded, host)
	return err
}

func restoreWriter(project, runtime, backup string, seeded hub.Position) error {
	restore := filepath.Join(project, restoreDir)
	joined := filepath.Join(restore, unseededJoined)
	if _, err := os.Lstat(joined); errors.Is(err, os.ErrNotExist) {
		if _, err := hub.Backup(backup, restore, seeded); err != nil {
			return err
		}
		if err := os.Rename(runtime, joined); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(project, "hub.local.toml")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(restore, runtime); err != nil {
		return err
	}
	f, err := factory.Open(runtime)
	if err != nil {
		return err
	}
	if target, err := f.RetiredTo(); err != nil || target != "" {
		return fmt.Errorf("the restored runtime is still retired to %q: %v", target, err)
	}
	return nil
}
