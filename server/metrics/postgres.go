package metrics

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

func TracePostgres(c *pgxpool.Config) { c.ConnConfig.Tracer = postgresTracer{} }

type postgresTracer struct{}

type startedKey struct{}

func started(ctx context.Context) context.Context {
	return context.WithValue(ctx, startedKey{}, time.Now())
}

func ended(ctx context.Context) {
	if at, ok := ctx.Value(startedKey{}).(time.Time); ok {
		reqtrace.Add(reqtrace.Postgres, time.Since(at))
	}
}

func (postgresTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return started(ctx)
}

func (postgresTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	ended(ctx)
}

func (postgresTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return started(ctx)
}

func (postgresTracer) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}

func (postgresTracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchEndData) {
	ended(ctx)
}

func (postgresTracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return started(ctx)
}

func (postgresTracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireEndData) {
	ended(ctx)
}
