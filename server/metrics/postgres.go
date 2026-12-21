package metrics

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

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

func Written(sql string, args []any) int64 {
	if !writes(sql) {
		return 0
	}
	var n int64
	for _, a := range args {
		n += argBytes(a)
	}
	return n
}

func sqlWords(sql string) []string {
	return strings.FieldsFunc(strings.ToUpper(sql), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("(),;", r)
	})
}

func writingVerb(word string) bool {
	switch word {
	case "INSERT", "UPDATE", "DELETE", "MERGE", "COPY":
		return true
	}
	return false
}

func writes(sql string) bool {
	words := sqlWords(sql)
	if len(words) == 0 {
		return false
	}
	if words[0] == "WITH" {
		return slices.ContainsFunc(words[1:], func(w string) bool { return w != "COPY" && writingVerb(w) })
	}
	return writingVerb(words[0])
}

func argBytes(a any) int64 {
	switch v := a.(type) {
	case nil:
		return 0
	case string:
		return int64(len(v))
	case []byte:
		return int64(len(v))
	case bool:
		return 1
	case time.Time:
		return 8
	case fmt.Stringer:
		return int64(len(v.String()))
	}
	r := reflect.ValueOf(a)
	switch r.Kind() {
	case reflect.Pointer:
		if r.IsNil() {
			return 0
		}
		return argBytes(r.Elem().Interface())
	case reflect.String:
		return int64(r.Len())
	case reflect.Slice, reflect.Array:
		if r.Type().Elem().Kind() == reflect.Uint8 {
			return int64(r.Len())
		}
		var n int64
		for i := range r.Len() {
			n += argBytes(r.Index(i).Interface())
		}
		return n
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return int64(r.Type().Size())
	}
	return int64(len(fmt.Sprint(a)))
}

func (postgresTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	reqtrace.Statement(Written(data.SQL, data.Args))
	return started(ctx)
}

func (postgresTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	ended(ctx)
}

func (postgresTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return started(ctx)
}

func (postgresTracer) TraceBatchQuery(_ context.Context, _ *pgx.Conn, data pgx.TraceBatchQueryData) {
	reqtrace.Statement(Written(data.SQL, data.Args))
}

func (postgresTracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchEndData) {
	ended(ctx)
}

func (postgresTracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return started(ctx)
}

func (postgresTracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireEndData) {
	ended(ctx)
}
