package driver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LeaseMinter mints an agent session's lease credential (SPEC 17.3, 22.5
// decision 2): a bearer that acts as principal on item at epoch only, while
// that lease is live. At a sign-in hub the driver exchanges its own device
// grant for it (hub.LeaseExchange); the session never holds that grant.
type LeaseMinter interface {
	LeaseCredential(ctx context.Context, principal, item string, epoch uint64) (string, error)
}

// credentialPath is where a session's lease credential is written:
// runtime/credentials/<item>-<epoch>.
func (d *Driver) credentialPath(item string, epoch uint64) string {
	return filepath.Join(d.runtime(), "credentials", fmt.Sprintf("%s-%d", item, epoch))
}

// writeCredential mints the lease credential of item at epoch for principal
// and writes it (mode 0600, the directory 0700) for the session to name as
// SATELLE_TOKEN_FILE. It returns the file's path.
func (d *Driver) writeCredential(ctx context.Context, principal, item string, epoch uint64) (string, error) {
	token, err := d.Credentials.LeaseCredential(ctx, principal, item, epoch)
	if err != nil {
		return "", err
	}
	if token = strings.TrimSpace(token); token == "" {
		return "", errors.New("the hub returned no lease credential")
	}
	path := d.credentialPath(item, epoch)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".credential-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(token + "\n")
	if err = errors.Join(err, tmp.Chmod(0o600), tmp.Close()); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// dropCredential removes a session's lease credential once its session has
// ended or its lease was abandoned. The hub refuses it by then anyway (the
// lease is no longer live); removing it keeps runtime/ from collecting them.
func (d *Driver) dropCredential(item string, epoch uint64) {
	_ = os.Remove(d.credentialPath(item, epoch))
}
