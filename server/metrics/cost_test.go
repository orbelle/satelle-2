package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestAC1OnlyTheArgumentsOfWritingStatementsCountAsWrittenWhateverWhitespaceFollowsTheVerb(t *testing.T) {
	state := json.RawMessage(`{"id":"sto_1"}`)
	for _, c := range []struct {
		sql  string
		args []any
		want int64
	}{
		{"SELECT seq, hash FROM hub_heads WHERE factory = $1", []any{"fac_1"}, 0},
		{"  insert INTO hub_events (factory, seq, event) VALUES ($1, $2, $3)", []any{"fac_1", int64(7), []byte("0123456789")}, 5 + 8 + 10},
		{"UPDATE hub_items SET body = $2 WHERE factory = $1", []any{"fac_1", state, nil}, 5 + int64(len(state))},
		{"DELETE FROM hub_lease_expiries WHERE factory = $1 AND subject = ANY($2)", []any{"fac_1", []string{"sto_1", "sto_22"}}, 5 + 5 + 6},
		{"WITH moved AS (UPDATE hub_heads SET seq = $1 RETURNING seq) SELECT seq FROM moved", []any{uint64(3), true, time.Unix(0, 0)}, 8 + 1 + 8},
		{"WITH heads AS (SELECT seq FROM hub_heads) SELECT seq FROM heads", []any{"fac_1"}, 0},
		{"begin", nil, 0},
		{"INSERT\tINTO hub_events (factory) VALUES ($1)", []any{"fac_1"}, 5},
		{"\n\t\tUPDATE\n\t\thub_items SET body = $2 WHERE factory = $1", []any{"fac_1", state}, 5 + int64(len(state))},
		{"DELETE\nFROM hub_lease_expiries WHERE factory = $1", []any{"fac_1"}, 5},
		{"MERGE\r\nINTO hub_items USING hub_heads ON true WHEN MATCHED THEN DO NOTHING", []any{"fac_1"}, 5},
		{"COPY\thub_events FROM STDIN", []any{"fac_1"}, 5},
		{"WITH\nmoved AS (\n\tINSERT\tINTO hub_heads (seq) VALUES ($1) RETURNING seq) SELECT seq FROM moved", []any{uint64(3)}, 8},
		{"WITH moved AS(DELETE\nFROM hub_heads RETURNING seq) SELECT seq FROM moved", []any{"fac_1"}, 5},
		{"WITH\theads AS (SELECT updated_at FROM hub_heads) SELECT inserted FROM heads", []any{"fac_1"}, 0},
	} {
		if got := Written(c.sql, c.args); got != c.want {
			t.Errorf("AC1: %q with %v wrote %d bytes, want %d", c.sql, c.args, got, c.want)
		}
	}
}

func TestAC1EachRequestsStatementsAndWrittenBytesAreCountedByRoute(t *testing.T) {
	m := New(nil, false, 0, 0)
	tracer := postgresTracer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/command", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		tracer.TraceQueryEnd(tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "SELECT 1"}), nil, pgx.TraceQueryEndData{})
		if r.Method == "POST" {
			tracer.TraceQueryEnd(tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "INSERT INTO hub_events VALUES ($1)", Args: []any{"twelve bytes"}}), nil, pgx.TraceQueryEndData{})
			tracer.TraceBatchQuery(ctx, nil, pgx.TraceBatchQueryData{SQL: "UPDATE hub_heads SET seq = $1", Args: []any{int64(2)}})
		}
	})
	h := m.Requests(mux)
	for _, method := range []string{"GET", "POST", "POST"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, "/v1/command", nil))
	}
	tracer.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: "INSERT INTO hub_events VALUES ($1)", Args: []any{"outside any request"}})
	if got := m.Cost("POST /v1/command"); got != (RouteCost{Requests: 2, Statements: 6, Written: 2 * (12 + 8)}) {
		t.Errorf("AC1: POST /v1/command cost %+v", got)
	}
	if got := m.Cost("GET /v1/command"); got != (RouteCost{Requests: 1, Statements: 1}) {
		t.Errorf("AC1: GET /v1/command cost %+v", got)
	}
	var out bytes.Buffer
	m.Write(&out)
	for _, want := range []string{
		"# TYPE satelle_postgres_statements_total counter",
		`satelle_postgres_statements_total{route="POST /v1/command"} 6`,
		`satelle_postgres_written_bytes_total{route="POST /v1/command"} 40`,
		`satelle_postgres_statements_total{route="GET /v1/command"} 1`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("AC1: /metrics lacks %q", want)
		}
	}
}
