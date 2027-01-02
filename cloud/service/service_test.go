package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type lines struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lines) find(t *testing.T, pattern string) string {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		l.mu.Lock()
		m := regexp.MustCompile(pattern).FindStringSubmatch(l.text.String())
		l.mu.Unlock()
		if m != nil {
			return m[1]
		}
	}
	t.Fatalf("the log never held %s:\n%s", pattern, l.text.String())
	return ""
}

type running struct {
	address, metrics string
	log              *lines
	stop             func() error
}

func start(t *testing.T, known func() (int, error), work http.Handler, open *Service, args ...string) running {
	t.Helper()
	return telling(t, nil, known, work, open, args...)
}

func telling(t *testing.T, tell func(context.Context, cloud.Copy) error, known func() (int, error), work http.Handler, open *Service, args ...string) running {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	log := &lines{}
	p := Program{Name: "satelle-trial", Version: "1.2.3", Commit: "abc", Usage: "usage", Address: "127.0.0.1:0",
		Open: func(_ context.Context, s *Service) (Work, error) {
			*open = *s
			return Work{Handler: work, Known: func(context.Context) (int, error) { return known() }, Tell: tell, Close: func() {}}, nil
		}}
	done := make(chan error, 1)
	go func() {
		done <- p.Run(ctx, append([]string{"serve", "--metrics-addr", "127.0.0.1:0"}, args...), io.Discard, log)
	}()
	r := running{log: log, stop: func() error { cancel(); return <-done }}
	r.address = "http://" + log.find(t, `requests listening on (\S+)\n`)
	r.metrics = "http://" + log.find(t, `metrics listening on (\S+)\n`)
	return r
}

func level() (int, error) { return 1, nil }

func get(t *testing.T, address string, header ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestAC9HealthSaysItsOwnNameAndWhetherTheDatabaseAnswers(t *testing.T) {
	t.Setenv(machineSetting, "machine-7")
	var at int
	var refused error
	r := start(t, func() (int, error) { return at, refused }, http.NotFoundHandler(), &Service{}, "--behind-proxy")
	for _, c := range []struct {
		at      int
		refused error
		status  int
		want    string
	}{
		{1, nil, http.StatusOK, `"database":true,"schema":1}`},
		{2, nil, http.StatusOK, `"database":true,"schema":2}`},
		{3, errors.New("no"), http.StatusServiceUnavailable, `"database":false,"schema":3}`},
		{0, errors.New("no"), http.StatusServiceUnavailable, `"database":false,"schema":0}`},
	} {
		at, refused = c.at, c.refused
		want := `{"name":"satelle-trial","version":"1.2.3","commit":"abc","machine":"machine-7",` + c.want
		if status, body := get(t, r.address+cloud.HealthPath); status != c.status || strings.TrimSpace(body) != want {
			t.Errorf("AC9: AC4 of the schema: %d %s", status, body)
		}
	}
	if err := r.stop(); err != nil {
		t.Error(err)
	}
}

func TestHealthIsLeftToTheWorkAtAnAddressThatItAnswersItself(t *testing.T) {
	t.Parallel()
	says := func(text string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, text) }
	}
	own := http.NewServeMux()
	own.HandleFunc("GET "+cloud.HealthPath, says("health"))
	some := func(name string) bool { return name == "api.satelle.example" }
	for _, c := range []struct {
		elsewhere func(string) bool
		at, want  string
	}{
		{some, "api.satelle.example", "work"},
		{some, "satelle.example", "health"},
		{nil, "api.satelle.example", "health"},
	} {
		answer := httptest.NewRecorder()
		through(own, Work{Handler: says("work"), Elsewhere: c.elsewhere}, false).ServeHTTP(answer, httptest.NewRequest(http.MethodGet, "https://"+c.at+cloud.HealthPath, nil))
		if got := answer.Body.String(); got != c.want {
			t.Errorf("at %s the answer is that of the %s, and not of the %s", c.at, got, c.want)
		}
	}
}

func TestAC3HealthLogsOnceThatTheDatabaseIsNotReadyAndOnceThatItIs(t *testing.T) {
	t.Parallel()
	log := &lines{}
	known := errors.New("the reason")
	health := Program{Name: "satelle-trial"}.health(func(context.Context) (int, error) { return 0, known }, stdlog.New(log, "", 0))
	for _, known = range []error{errors.New("the reason"), known, nil, nil} {
		health(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, cloud.HealthPath, nil))
	}
	if got := log.text.String(); got != "the database is not ready: the reason\nthe database is ready\n" {
		t.Errorf("AC3: the log holds\n%s", got)
	}
}

func TestAHealthCheckWhoseAskerWentAwayDoesNotBlameTheDatabase(t *testing.T) {
	t.Parallel()
	log := &lines{}
	ctx, leave := context.WithCancel(t.Context())
	health := Program{Name: "satelle-trial"}.health(func(context.Context) (int, error) {
		leave()
		return 0, errors.New("the database does not answer")
	}, stdlog.New(log, "", 0))
	for _, asker := range []context.Context{ctx, t.Context()} {
		health(httptest.NewRecorder(), httptest.NewRequestWithContext(asker, http.MethodGet, cloud.HealthPath, nil))
	}
	if got := log.text.String(); got != "a health check ended because its asker went away\nthe database is not ready: the database does not answer\n" {
		t.Errorf("the log holds\n%s", got)
	}
}

func TestAC9TheReportCountsRequestsTimesErrorsAndTheDatabase(t *testing.T) {
	t.Parallel()
	var s Service
	mux := http.NewServeMux()
	statement := func(ctx context.Context, err error) {
		s.Report.TraceQueryEnd(s.Report.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{}), nil, pgx.TraceQueryEndData{Err: err, CommandTag: pgconn.NewCommandTag("SELECT 7")})
	}
	mux.HandleFunc("GET /things/{id}", func(w http.ResponseWriter, r *http.Request) {
		statement(r.Context(), nil)
		statement(r.Context(), errors.New("no"))
		ctx := s.Report.TraceBatchStart(r.Context(), nil, pgx.TraceBatchStartData{})
		for range 2 {
			s.Report.TraceBatchQuery(ctx, nil, pgx.TraceBatchQueryData{CommandTag: pgconn.NewCommandTag("SELECT 5")})
		}
		s.Report.TraceBatchEnd(ctx, nil, pgx.TraceBatchEndData{})
	})
	mux.HandleFunc("GET /broken", func(w http.ResponseWriter, r *http.Request) {
		s.Machine(func(http.ResponseWriter, *http.Request) error { return errors.New("the reason") }).ServeHTTP(w, r)
	})
	r := start(t, level, mux, &s)
	get(t, r.address+"/things/secret-1")
	get(t, r.address+"/things/secret-2")
	if status, body := get(t, r.address+"/broken"); status != http.StatusInternalServerError || strings.Contains(body, "the reason") {
		t.Errorf("AC9: a fault answers %d %s", status, body)
	}
	r.log.find(t, `(GET /broken failed: the reason)`)
	_, text := get(t, r.metrics+"/metrics")
	for _, want := range []string{
		`satelle_requests_total{service="satelle-trial",route="GET /things/{id}",kind="service",status="200"} 2`,
		`satelle_requests_total{service="satelle-trial",route="GET /broken",kind="service",status="500"} 1`,
		`satelle_request_seconds_count{service="satelle-trial",route="GET /things/{id}",kind="service"} 2`,
		`satelle_request_seconds_bucket{service="satelle-trial",route="GET /things/{id}",kind="service",le="+Inf"} 2`,
		`satelle_request_errors_total{service="satelle-trial",route="GET /broken",kind="service"} 1`,
		`satelle_database_statements_total{service="satelle-trial",route="GET /things/{id}",kind="service"} 8`,
		`satelle_database_rows_total{service="satelle-trial",route="GET /things/{id}",kind="service"} 48`,
		`satelle_database_errors_total{service="satelle-trial",route="GET /things/{id}",kind="service"} 2`,
		`satelle_database_seconds_total{service="satelle-trial",route="GET /things/{id}",kind="service"} `,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("AC9: the report does not hold %s", want)
		}
	}
	if strings.Contains(text, "secret-1") {
		t.Errorf("AC9: the report holds a path:\n%s", text)
	}
	if status, _ := get(t, r.address+"/metrics"); status != http.StatusNotFound {
		t.Errorf("AC9: the report is on the public address: %d", status)
	}
	if err := r.stop(); err != nil {
		t.Error(err)
	}
}

type toldCopies struct {
	mu    sync.Mutex
	fault error
	tries int
	all   []cloud.Copy
}

func (c *toldCopies) tell(_ context.Context, said cloud.Copy) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tries++
	if c.fault == nil {
		c.all = append(c.all, said)
	}
	return c.fault
}

func (c *toldCopies) now() (tries int, last cloud.Copy, texts []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, said := range c.all {
		last = said
		for _, l := range said.Lines {
			texts = append(texts, l.Text)
		}
	}
	return c.tries, last, texts
}

func TestACopyTellsItsHealthItsFiguresAndItsLastLines(t *testing.T) {
	t.Setenv(machineSetting, "machine-7")
	const last = "stopping: the requests in flight have 25s"
	broken := func() (int, error) { return 3, errors.New("no") }
	until := func(what string, done func() bool) {
		t.Helper()
		testutil.Until(t, 5*time.Millisecond, what, done, nil)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /things/{id}", func(http.ResponseWriter, *http.Request) {})

	var s Service
	works := &toldCopies{}
	r := telling(t, works.tell, broken, mux, &s)
	get(t, r.address+"/things/1")
	until("the request is counted", func() bool {
		_, figures := get(t, r.metrics+"/metrics")
		return strings.Contains(figures, `route="GET /things/{id}"`)
	})
	s.Log.Printf("a thing was made, number %d", 1)
	until("the line is told", func() bool {
		_, _, texts := works.now()
		return slices.Contains(texts, "a thing was made, number 1")
	})
	_, said, _ := works.now()
	if want := (cloud.Health{Name: "satelle-trial", Version: "1.2.3", Commit: "abc", Machine: "machine-7", Schema: 3}); said.Health != want || said.ID != "machine-7" {
		t.Errorf("the copy tells %+v as %q and not %+v", said.Health, said.ID, want)
	}
	_, figures := get(t, r.metrics+"/metrics")
	of := func(text string) (lines []string) {
		for line := range strings.Lines(text) {
			if strings.Contains(line, `route="GET /things/{id}"`) {
				lines = append(lines, line)
			}
		}
		return lines
	}
	if want := of(figures); len(want) == 0 || !slices.Equal(of(said.Figures), want) {
		t.Errorf("the copy tells of the route\n%q\nand GET /metrics\n%q", of(said.Figures), want)
	}
	if err := r.stop(); err != nil {
		t.Error(err)
	}
	_, _, texts := works.now()
	if slices.Sort(texts); len(slices.Compact(slices.Clone(texts))) != len(texts) || !slices.Contains(texts, last) {
		t.Errorf("a line is told twice, or not the last one: %q", texts)
	}

	fails := &toldCopies{fault: errors.New("the database is away")}
	r = telling(t, fails.tell, level, mux, &s)
	until("a telling has failed", func() bool { tries, _, _ := fails.now(); return tries != 0 })
	r.log.find(t, `(is told again: the database is away)`)
	for n := range 600 {
		s.Log.Printf("line %d", n)
	}
	fails.mu.Lock()
	fails.fault = nil
	fails.mu.Unlock()
	if err := r.stop(); err != nil {
		t.Error(err)
	}
	if _, _, texts = fails.now(); len(texts) != 500 || texts[0] != "line 101" || texts[498] != "line 599" || texts[499] != last {
		t.Errorf("after 600 lines %d are told: %q", len(texts), texts)
	}
}

func TestACopyTellsSinceWhenItRunsHowFastItsDatabaseAnswersAndItsErrorsByKind(t *testing.T) {
	t.Parallel()
	var s Service
	mux := http.NewServeMux()
	mux.Handle("GET /things/{id}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Machine(func(http.ResponseWriter, *http.Request) error {
			return fmt.Errorf("ann reads 7: %w", &pgconn.PgError{Code: "57014", Message: "a secret"})
		}).ServeHTTP(w, r)
	}))
	mux.HandleFunc("GET /busy", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	mux.HandleFunc("GET /told", func(_ http.ResponseWriter, r *http.Request) { Fail(r.Context(), cloud.Own("a word of our own")) })
	mux.HandleFunc("GET /refused", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	mux.HandleFunc("POST /panic", func(http.ResponseWriter, *http.Request) { panic("a secret") })

	works := &toldCopies{}
	var mu sync.Mutex
	var away error
	known := func() (int, error) {
		mu.Lock()
		defer mu.Unlock()
		if away == nil {
			time.Sleep(3 * time.Millisecond)
		}
		return 1, away
	}
	before := time.Now()
	r := telling(t, works.tell, known, mux, &s)
	until := func(what string, done func(cloud.Copy) bool) (said cloud.Copy) {
		t.Helper()
		testutil.Until(t, 5*time.Millisecond, what, func() bool {
			s.Log.Printf("tell now")
			_, said, _ = works.now()
			return done(said)
		}, nil)
		return said
	}
	first := until("the copy tells", func(said cloud.Copy) bool { return said.Name != "" })
	if first.Started.Before(before) || first.Started.After(time.Now()) || first.DatabaseMS == nil || *first.DatabaseMS < 3 || first.Errors == nil || len(first.Errors) != 0 {
		t.Errorf("at first the copy tells %+v", first.Vitals)
	}
	for _, path := range []string{"/things/1", "/things/2", "/busy", "/told", "/refused"} {
		get(t, r.address+path)
	}
	if answer, err := http.Post(r.address+"/panic", "", nil); err == nil {
		answer.Body.Close()
		t.Errorf("a handler that broke off answers %d", answer.StatusCode)
	}
	s.Report.Task(t.Context(), KindService, "carry", func(context.Context) error { return context.DeadlineExceeded })
	Fail(s.Report.Under(t.Context(), KindService, "state"), errors.New("a secret"))
	Fail(t.Context(), errors.New("of nothing that is counted"))
	mu.Lock()
	away = errors.New("the database is away")
	mu.Unlock()
	get(t, r.address+cloud.HealthPath)
	want := []cloud.Errors{
		{Route: "GET /busy", Shows: "status 503", Count: 1},
		{Route: "GET /healthz", Shows: "*errors.errorString", Count: 1},
		{Route: "GET /things/{id}", Shows: "SQLSTATE 57014", Count: 2},
		{Route: "GET /told", Shows: "a word of our own", Count: 1},
		{Route: "POST /panic", Shows: httpFault, Count: 1},
		{Route: "carry", Shows: "it took too long", Count: 1},
		{Route: "state", Shows: "*errors.errorString", Count: 1},
	}
	last := until("the copy tells that its database is away", func(said cloud.Copy) bool { return !said.Database && len(said.Errors) == len(want) })
	if !slices.Equal(last.Errors, want) {
		t.Errorf("the copy tells the errors\n%+v\nand not\n%+v", last.Errors, want)
	}
	if !last.Started.Equal(first.Started) || last.DatabaseMS == nil || *last.DatabaseMS < 3 {
		t.Errorf("without its database the copy tells %+v, and told %+v", last.Vitals, first.Vitals)
	}
	if err := r.stop(); err != nil {
		t.Error(err)
	}
}

func TestAC1BehindAProxyOnlyWhatCameOverTLSIsServed(t *testing.T) {
	t.Parallel()
	r := start(t, level, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), &Service{}, "--behind-proxy")
	for want, header := range map[int][]string{http.StatusOK: {"X-Forwarded-Proto", "https"}, http.StatusForbidden: {"X-Forwarded-Proto", "http"}} {
		if status, _ := get(t, r.address+"/", header...); status != want {
			t.Errorf("AC1: %v gives %d", header, status)
		}
	}
	if status, _ := get(t, r.address+"/"); status != http.StatusForbidden {
		t.Errorf("AC1: with no header: %d", status)
	}
	if err := r.stop(); err != nil {
		t.Error(err)
	}
}

func TestAC1AStoppingServiceFinishesTheRequestsInFlight(t *testing.T) {
	t.Parallel()
	entered, leave := make(chan struct{}), make(chan struct{})
	r := start(t, level, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-leave
		io.WriteString(w, "finished")
	}), &Service{}, "--drain", "20s")
	answer := make(chan string, 1)
	go func() {
		_, body := get(t, r.address+"/")
		answer <- body
	}()
	<-entered
	stopped := make(chan error, 1)
	go func() { stopped <- r.stop() }()
	r.log.find(t, `(stopping: the requests in flight have 20s)`)
	close(leave)
	if body := <-answer; body != "finished" {
		t.Errorf("AC1: the request in flight got %q", body)
	}
	if err := <-stopped; err != nil {
		t.Error(err)
	}
}

func TestAHandlerCanGiveARequestMoreTimeToBeRead(t *testing.T) {
	t.Parallel()
	given := make(chan error, 1)
	r := start(t, level, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		given <- http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Hour))
	}), &Service{})
	get(t, r.address+"/")
	if err := <-given; err != nil {
		t.Errorf("a request that takes long is cut off, as no more time can be given: %v", err)
	}
	if err := r.stop(); err != nil {
		t.Error(err)
	}
}

func TestAC1ServeListensOnlyWhereItMay(t *testing.T) {
	t.Parallel()
	p := Program{Name: "satelle-trial", Usage: "the usage", Address: "127.0.0.1:0", Open: func(context.Context, *Service) (Work, error) {
		return Work{}, errors.New("it was opened")
	}}
	for args, want := range map[string]string{
		"serve": "it was opened", "serve --behind-proxy --addr 10.1.2.3:80 --metrics-addr 10.1.2.3:81 --drain 3s": "it was opened",
		"serve --addr 0.0.0.0:80 --behind-proxy": "--addr", "serve --addr 8.8.8.8:80 --behind-proxy": "--addr", "serve --addr 10.1.2.3:80": "--behind-proxy",
		"serve --metrics-addr 0.0.0.0:81": "--metrics-addr", "serve --metrics-addr 8.8.8.8:81": "--metrics-addr", "serve more": "the usage",
		"serve --data /data": "the usage", "serve --drain 0s": "the usage", "": "the usage", "run": "the usage",
	} {
		if err := p.Run(t.Context(), strings.Fields(args), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("AC1: %q: %v", args, err)
		}
	}
	found, err := addresses("private:9091", func(net.IP) bool { return true })
	if err == nil && (len(found) == 0 || !strings.HasSuffix(found[0], ":9091")) || err != nil && !strings.Contains(err.Error(), "no private address") {
		t.Errorf("AC1: private is %v, %v", found, err)
	}
	var out bytes.Buffer
	if err := (Program{Name: "satelle-trial", Version: "1.2.3", Commit: "abc"}).Run(t.Context(), []string{"version"}, &out, io.Discard); err != nil || out.String() != "satelle-trial version 1.2.3 commit abc\n" {
		t.Errorf("AC1: version says %q %v", out.String(), err)
	}
}

func TestAC8TheReportCountsCallsByToolOutcomeAndTime(t *testing.T) {
	t.Parallel()
	r := NewReport("satelle-trial")
	said := func() string {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return rec.Body.String()
	}
	if text := said(); strings.Contains(text, "satelle_mcp") {
		t.Errorf("AC8: with no call the report holds\n%s", text)
	}
	r.Called("overview", "answered", 0.02)
	r.Called("overview", "answered", 2)
	r.Called("overview", "wait", 0.001)
	text := said()
	for _, want := range []string{
		"# TYPE satelle_mcp_call_seconds histogram",
		`satelle_mcp_call_seconds_bucket{service="satelle-trial",tool="overview",outcome="answered",le="0.05"} 1`,
		`satelle_mcp_call_seconds_bucket{service="satelle-trial",tool="overview",outcome="answered",le="+Inf"} 2`,
		`satelle_mcp_call_seconds_sum{service="satelle-trial",tool="overview",outcome="answered"} 2.02`,
		`satelle_mcp_call_seconds_count{service="satelle-trial",tool="overview",outcome="answered"} 2`,
		`satelle_mcp_call_seconds_count{service="satelle-trial",tool="overview",outcome="wait"} 1`,
	} {
		if !strings.Contains(text, want+"\n") {
			t.Errorf("AC8: the report lacks %s:\n%s", want, text)
		}
	}
}

func TestAC8TheReportCountsATaskApartFromTheRequests(t *testing.T) {
	t.Parallel()
	r := NewReport("satelle-trial")
	broken := errors.New("no")
	for _, fault := range []error{nil, broken} {
		if err := r.Task(t.Context(), KindPage, "look", func(ctx context.Context) error {
			r.TraceQueryEnd(r.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{}), nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 7")})
			return fault
		}); err != fault {
			t.Errorf("AC8: the task answers %v and not %v", err, fault)
		}
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	text := rec.Body.String()
	for _, want := range []string{
		`satelle_request_seconds_count{service="satelle-trial",route="look",kind="page"} 2`,
		`satelle_request_errors_total{service="satelle-trial",route="look",kind="page"} 1`,
		`satelle_database_statements_total{service="satelle-trial",route="look",kind="page"} 2`,
		`satelle_database_rows_total{service="satelle-trial",route="look",kind="page"} 14`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("AC8: the report does not hold %s:\n%s", want, text)
		}
	}
	if strings.Contains(text, "satelle_requests_total{") || strings.Contains(text, `route="none"`) {
		t.Errorf("AC8: a task is counted as a request:\n%s", text)
	}
}
