package ledgerpg

import (
	"context"
	"time"
)

type PoolUse struct {
	Max          int32   `json:"max"`
	Total        int32   `json:"total"`
	Acquired     int32   `json:"acquired"`
	Idle         int32   `json:"idle"`
	Constructing int32   `json:"constructing"`
	Acquires     int64   `json:"acquires"`
	EmptyWaits   int64   `json:"empty_waits"`
	WaitSeconds  float64 `json:"wait_seconds"`
}

func (db *DB) Check(ctx context.Context) (time.Duration, error) {
	start := time.Now()
	var n int64
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM hub_factories`).Scan(&n); err != nil {
		return time.Since(start), db.fail("query the ledger", err)
	}
	return time.Since(start), nil
}

func (db *DB) PoolUse() PoolUse {
	s := db.pool.Stat()
	return PoolUse{Max: s.MaxConns(), Total: s.TotalConns(), Acquired: s.AcquiredConns(), Idle: s.IdleConns(),
		Constructing: s.ConstructingConns(), Acquires: s.AcquireCount(), EmptyWaits: s.EmptyAcquireCount(),
		WaitSeconds: s.AcquireDuration().Seconds()}
}
