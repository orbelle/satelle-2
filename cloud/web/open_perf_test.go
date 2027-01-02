//go:build perf

package web_test

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	eachIsLoaded  = 6 * time.Second
	storiesEnded  = 1900
	clientsAsking = 12
)

func TestOpenPagesAreMeasuredBeforeAndAfter(t *testing.T) {
	folder := os.Getenv("MEASURED_SERVER")
	if folder == "" {
		folder = program(t)
	}
	l := placed(t, grown(t, storiesEnded, 36, 1300, time.Now()))
	var clients []string
	for range clientsAsking {
		_, token, _ := granted(t, l.server, l.browser)
		clients = append(clients, token)
	}
	server := pin(t, folder, cloud.ServerName, 0, l.settings(l.Server)...)
	session := l.browser.Cookie(l.server, "satelle-session")
	l.Stop()
	testutil.Until(t, 200*time.Millisecond, "the server has read the ledger", func() bool { return l.reached(l.events[len(l.events)-1].Sequence) }, server.log.String)
	cloudtest.Exec(t, l.Owner, "VACUUM ANALYZE")

	asks := func(method, path, body string) *http.Request {
		r, err := http.NewRequestWithContext(t.Context(), method, server.address+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	page := func(path string) func() *http.Request {
		return func() *http.Request {
			r := asks(http.MethodGet, path, "")
			r.AddCookie(session)
			return r
		}
	}
	var asked atomic.Int64
	overview := func() *http.Request {
		r := asks(http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+largeCall("overview")+`}`)
		r.Header.Set("Authorization", "Bearer "+clients[int(asked.Add(1))%len(clients)])
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		return r
	}
	statements := func(route string) float64 {
		answer, err := http.Get(server.metrics + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		text, err := io.ReadAll(answer.Body)
		if err != nil {
			t.Fatal(err)
		}
		return metricIn(t, string(text), "satelle_database_statements_total", route) + metricIn(t, string(text), "satelle_database_statements_total", "visit")
	}
	load := func(ask func() *http.Request) bool {
		answer, err := http.DefaultTransport.RoundTrip(ask())
		if err != nil {
			return false
		}
		defer answer.Body.Close()
		body, err := io.ReadAll(answer.Body)
		return err == nil && answer.StatusCode == http.StatusOK && !strings.Contains(string(body), isRead) && !strings.Contains(string(body), `"isError":true`)
	}

	var out strings.Builder
	fmt.Fprintln(&out, "| What | Loads each second | Answered | No answer | Statements each second | Processor ms each second |\n|---|---|---|---|---|---|")
	const route = "GET /f/{factory}/"
	for _, m := range []struct {
		name, route string
		ask         func() *http.Request
	}{
		{"Active", route + "{$}", page("/f/north/")},
		{"the list of stories", route + "stories", page("/f/north/stories")},
		{"an open story", route + "stories/{item}", page("/f/north/stories/sto_00000000")},
		{"the overview of 12 AI clients", "/mcp", overview},
	} {
		if !load(m.ask) {
			t.Fatalf("%s is not answered", m.name)
		}
		for _, each := range []int{1, 10, 50} {
			time.Sleep(time.Second)
			var loads sync.WaitGroup
			var answered, refused atomic.Int64
			before, used := statements(m.route), server.used()
			next := time.NewTicker(time.Second / time.Duration(each))
			for range each * int(eachIsLoaded/time.Second) {
				<-next.C
				loads.Go(func() {
					if load(m.ask) {
						answered.Add(1)
					} else {
						refused.Add(1)
					}
				})
			}
			next.Stop()
			loads.Wait()
			lasted := eachIsLoaded.Seconds()
			worked := server.used() - used
			fmt.Fprintf(&out, "| %s | %d | %d | %d | %.1f | %.0f |\n", m.name, each, answered.Load(), refused.Load(), (statements(m.route)-before)/lasted, 1000*worked.Seconds()/lasted)
		}
	}
	t.Log("\n" + out.String())
}
