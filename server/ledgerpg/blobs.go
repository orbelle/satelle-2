package ledgerpg

import (
	"context"

	"github.com/orbelle/satelle/v2/blobstore"
)

type Blobs struct{ db *DB }

func (db *DB) Blobs() Blobs { return Blobs{db} }

func (b Blobs) Record(ctx context.Context, factory string, blob blobstore.Blob) error {
	if !blobstore.Valid(blob.Digest) {
		return blobstore.ErrInvalid
	}
	c, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	_, err := b.db.pool.Exec(c, `INSERT INTO hub_blobs (factory, sha256, size) VALUES ($1, $2, $3) ON CONFLICT (factory, sha256) DO NOTHING`,
		factory, blobstore.Hex(blob.Digest), blob.Size)
	if err != nil {
		return b.db.fail("record blob "+blob.Digest+" for factory "+factory, err)
	}
	return nil
}

func (b Blobs) Recorded(ctx context.Context, factory, digest string) (bool, error) {
	if !blobstore.Valid(digest) {
		return false, blobstore.ErrInvalid
	}
	c, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	var ok bool
	err := b.db.pool.QueryRow(c, `SELECT EXISTS (SELECT 1 FROM hub_blobs WHERE factory = $1 AND sha256 = $2)`,
		factory, blobstore.Hex(digest)).Scan(&ok)
	if err != nil {
		return false, b.db.fail("look up blob "+digest+" for factory "+factory, err)
	}
	return ok, nil
}

func (b Blobs) Holds(ctx context.Context, factory string) (bool, error) {
	c, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	var ok bool
	err := b.db.pool.QueryRow(c, `SELECT EXISTS (SELECT 1 FROM hub_blobs WHERE factory = $1)`, factory).Scan(&ok)
	if err != nil {
		return false, b.db.fail("look up the blobs of factory "+factory, err)
	}
	return ok, nil
}

func (b Blobs) Listed(ctx context.Context, factory string) ([]string, error) {
	c, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	rows, err := b.db.pool.Query(c, `SELECT sha256 FROM hub_blobs WHERE factory = $1 ORDER BY sha256`, factory)
	if err != nil {
		return nil, b.db.fail("list the blobs of factory "+factory, err)
	}
	defer rows.Close()
	var held []string
	for rows.Next() {
		var hex string
		if err := rows.Scan(&hex); err != nil {
			return nil, b.db.fail("list the blobs of factory "+factory, err)
		}
		held = append(held, "sha256:"+hex)
	}
	if err := rows.Err(); err != nil {
		return nil, b.db.fail("list the blobs of factory "+factory, err)
	}
	return held, nil
}
