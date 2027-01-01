package hosttest

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type ToldLine struct {
	Anew  bool
	Last  json.RawMessage
	Parts map[string]struct {
		Whole bool
		Rows  []map[string]any
		Gone  []any
	}
}

func (l ToldLine) Ids(part string) (ids []string) {
	for _, r := range l.Parts[part].Rows {
		ids = append(ids, fmt.Sprint(r["id"]))
	}
	return ids
}

func Asked(t *testing.T, after json.RawMessage, parts string) *query.Question {
	t.Helper()
	text := `{"version":1,"parts":{` + parts + `}`
	if after != nil {
		text += `,"after":` + string(after)
	}
	q, err := query.Read([]byte(text + "}"))
	Must(t, err)
	return q
}

func (w *Trial) Queries(after json.RawMessage, goes factory.Going, parts string) (lines []ToldLine) {
	w.T.Helper()
	Must(w.T, factory.Query(w.T.Context(), w.Root, &factory.Opener{Form: "mine"}, Asked(w.T, after, parts), goes, func(text []byte) error {
		var l ToldLine
		err := json.Unmarshal(text, &l)
		lines = append(lines, l)
		return err
	}))
	return lines
}

func (w *Trial) Streams(after json.RawMessage, parts string) (next func(what string) ToldLine, end func()) {
	w.T.Helper()
	ctx, cancel := context.WithCancel(w.T.Context())
	lines, ended := make(chan ToldLine, 100), make(chan error, 1)
	go func() {
		ended <- factory.Query(ctx, w.Root, &factory.Opener{Form: "mine"}, Asked(w.T, after, parts), factory.Going{Follow: true}, func(text []byte) error {
			var l ToldLine
			err := json.Unmarshal(text, &l)
			lines <- l
			return err
		})
	}()
	end = func() {
		cancel()
		if err, first := <-ended; first && err != nil {
			w.T.Errorf("the stream ends with %v", err)
		}
	}
	return func(what string) (l ToldLine) {
		w.T.Helper()
		select {
		case l = <-lines:
		case err := <-ended:
			w.T.Fatalf("the stream ended before %s: %v", what, err)
		case <-time.After(testutil.Patience):
			w.T.Fatalf("no line says %s", what)
		}
		return l
	}, end
}
