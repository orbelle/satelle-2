package web_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/cloud/web"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAMachineThatLeftIsOnNoPageInNoAnswerToAClientAndNoAction(t *testing.T) {
	t.Parallel()
	c := newCounter(t).caller()
	m := maker{t: t, server: c.server, browser: c.browser, at: c.factory.at, works: true}
	key, _ := m.key("remotes", "north")
	said := m.statement(key)
	said.Host = "attic-box"
	status, answer := m.send(signed(key, said))
	var made cloud.Credential
	if err := json.Unmarshal([]byte(answer), &made); err != nil || status != http.StatusOK {
		t.Fatalf("the key signs in with %d: %v", status, err)
	}
	box := client.SignIn{Server: c.server, Hub: made.Hub, Principal: made.Principal, Token: made.Token, Key: made.Key}
	_, err := box.Join(t.Context(), "north", c.factory.kept[0], "")
	c.factory.must(err)
	var id int64
	beat := func() {
		t.Helper()
		n, err := box.Beat(t.Context(), "north", cloud.Beat{Version: "1", Offer: offertest.Of(`{"items":1}`)})
		c.factory.must(err)
		for _, h := range n.Hosts {
			if h.Machine == "attic-box" {
				id = h.ID
			}
		}
	}
	places := func() (found []string) {
		for _, page := range []string{"machines", "status", "now"} {
			if strings.Contains(c.browser.Open(c.server+"/f/north/"+page).Body, fmt.Sprintf(`id="machine-%d"`, id)) {
				found = append(found, page)
			}
		}
		if strings.Contains(c.browser.Open(c.server+"/f/north/now").Body, fmt.Sprintf("m%d: ", id)) {
			found = append(found, "an action")
		}
		if text, fault := called(t, c.session, "machines", map[string]any{"factory": "north"}); fault || strings.Contains(text, "attic-box") {
			found = append(found, "an AI client")
		}
		hosts, err := c.factory.at.Hosts(t.Context(), "north")
		c.factory.must(err)
		if slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.Machine == "attic-box" }) {
			found = append(found, "satelle status")
		}
		return found
	}
	unseen := func(minutes int) {
		t.Helper()
		cloudtest.Exec(t, c.Owner, fmt.Sprintf("UPDATE cloud.hosts SET seen = clock_timestamp() - interval '%d minutes', serves = clock_timestamp() - interval '%d minutes' WHERE host = (SELECT max(id) FROM cloud.credentials)", minutes, minutes))
	}
	is := func(when string, want ...string) {
		t.Helper()
		var got []string
		testutil.Until(t, 50*time.Millisecond, when, func() bool { got = places(); return slices.Equal(got, want) }, func() string { return fmt.Sprintf("it is in %q, and not in %q", got, want) })
	}
	everywhere := []string{"machines", "status", "now", "an action", "an AI client", "satelle status"}
	beat()
	unseen(2)
	is("a machine that is not seen for 2 minutes is an action", everywhere...)
	unseen(11)
	is("a machine that is not seen for 11 minutes is nowhere")
	beat()
	unseen(2)
	is("a machine that was seen again is back", everywhere...)
}

func TestTheHubAnswersEachCallOfAMachineOrSaysWhyNot(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	stranger, first, second, bound := signedIn(t, server, hub, b).Token, signedIn(t, server, hub, b).Token, signedIn(t, server, hub, b).Token, signedIn(t, server, hub, b).Token
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.credentials SET factory = 'elsewhere' WHERE id = (SELECT max(id) FROM cloud.credentials)")
	conn := cloudtest.Connect(t, s.Owner)
	defer conn.Close(t.Context())
	var next int64
	if err := conn.QueryRow(t.Context(), "SELECT max(id) FROM cloud.credentials WHERE factory = ''").Scan(&next); err != nil {
		t.Fatal(err)
	}
	events := cloudtest.Ledger(3, "{}")
	large := `{"version":"` + strings.Repeat("x", 1<<20) + `"}`

	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-cy', 'cy@example.com', 'cy')",
		"UPDATE cloud.credentials SET account = (SELECT id FROM cloud.accounts WHERE principal = 'cy') WHERE id = (SELECT min(id) FROM cloud.credentials)")
	asks := func(part string) string {
		where := map[string]string{"item": `"where":{"id":"sto_1"}`, "workflows": `"where":{"id":"v"}`, "record": `"where":{"id":1}`}[part]
		return `{"version":1,"parts":{"` + part + `":{` + where + `}}}`
	}

	type call struct {
		method, path, token string
		body                any
		status              int
	}
	refusals := func(of string) (all []call) {
		for _, part := range []string{"stories", "item", "applied", "workflows", "items", "status", "record"} {
			all = append(all, call{http.MethodPost, cloud.QueryPath + of, "", asks(part), http.StatusUnauthorized},
				call{http.MethodPost, cloud.QueryPath + "?factory=nowhere", first, asks(part), http.StatusNotFound},
				call{http.MethodPost, cloud.QueryPath + of, stranger, asks(part), http.StatusNotFound},
				call{http.MethodPost, cloud.QueryPath + of, bound, asks(part), http.StatusForbidden},
				call{http.MethodPost, cloud.QueryPath + of, second, asks(part), http.StatusOK})
		}
		return all
	}
	const factory, of = "north", "?factory=north"
	var at []string
	for _, c := range slices.Concat([]call{
		{http.MethodGet, cloud.HeadPath + of, "", nil, http.StatusUnauthorized},
		{http.MethodPost, cloud.PrimePath + of, "wrong", cloud.Beat{}, http.StatusUnauthorized},
		{http.MethodGet, cloud.HeadPath + of, first, nil, http.StatusNotFound},
		{http.MethodPost, cloud.PrimePath + of, first, cloud.Beat{}, http.StatusNotFound},
		{http.MethodPost, cloud.FactoriesPath, first, cloud.Join{First: events[0]}, http.StatusBadRequest},
		{http.MethodPost, cloud.FactoriesPath, bound, cloud.Join{Name: factory, First: events[0]}, http.StatusForbidden},
		{http.MethodPost, cloud.FactoriesPath, first, cloud.Join{Name: factory, First: events[0]}, http.StatusOK},
		{http.MethodPost, cloud.FactoriesPath, first, cloud.Join{Name: factory, First: cloudtest.Ledger(1, "other")[0]}, http.StatusConflict},
		{http.MethodPost, cloud.PrimePath + of, first, cloud.Beat{Version: "1"}, http.StatusOK},
		{http.MethodPost, cloud.PrimePath + of, second, cloud.Beat{Version: "2"}, http.StatusOK},
		{http.MethodPost, cloud.PrimePath + of, bound, cloud.Beat{}, http.StatusForbidden},
		{http.MethodPost, cloud.PrimePath + of, first, large, http.StatusRequestEntityTooLarge},
		{http.MethodPost, cloud.PrimePath + of, first, "{", http.StatusBadRequest},
		{http.MethodPost, cloud.LeadPath + of, bound, cloud.Lead{Host: next, Term: 2}, http.StatusForbidden},
		{http.MethodPost, cloud.LeadPath + of, first, "{", http.StatusBadRequest},
		{http.MethodPost, cloud.LeadPath + of, second, cloud.Lead{Host: next, Term: 2}, http.StatusPreconditionFailed},
		{http.MethodPost, cloud.LeadPath + of, first, cloud.Lead{Term: 2}, http.StatusConflict},
		{http.MethodPost, cloud.LeadPath + of, first, cloud.Lead{Host: next, Term: 2}, http.StatusOK},
		{http.MethodPost, cloud.EventsPath + of, first, events[2:], http.StatusConflict},
		{http.MethodPost, cloud.EventsPath + of, first, events[1:], http.StatusOK},
		{http.MethodPost, cloud.EventsPath + of, first, events[1:], http.StatusOK},
		{http.MethodPost, cloud.EventsPath + of, second, events[1:], http.StatusPreconditionFailed},
		{http.MethodPost, cloud.EventsPath + of + "&term=x", first, events[1:], http.StatusBadRequest},
		{http.MethodGet, cloud.EventsPath + of + "&after=1", second, nil, http.StatusOK},
		{http.MethodGet, cloud.EventsPath + of + "&after=x", second, nil, http.StatusBadRequest},
		{http.MethodGet, cloud.HeadPath + of, second, nil, http.StatusOK},
		{http.MethodGet, cloud.HostsPath + of, second, nil, http.StatusOK},
		{http.MethodGet, cloud.SessionsPath + of, "", nil, http.StatusUnauthorized},
		{http.MethodGet, cloud.SessionsPath + of, stranger, nil, http.StatusNotFound},
		{http.MethodGet, cloud.SessionsPath + of, bound, nil, http.StatusForbidden},
		{http.MethodGet, cloud.SessionsPath + of + "&after=x", second, nil, http.StatusBadRequest},
		{http.MethodGet, cloud.SessionsPath + of, second, nil, http.StatusOK},
	}, refusals(of), []call{
		{http.MethodPost, cloud.QueryPath + of, second, asks("tales"), http.StatusBadRequest},
		{http.MethodPost, cloud.QueryPath + of, second, asks("actions"), http.StatusBadRequest},
		{http.MethodPost, cloud.QueryPath + of, second, asks("messages"), http.StatusBadRequest},
		{http.MethodPost, cloud.QueryPath + of, second, asks("events"), http.StatusOK},
		{http.MethodPost, cloud.OrdersPath + of, second, cloud.Order{ID: "ord_1", What: "status"}, http.StatusOK},
		{http.MethodPost, cloud.OrdersPath + of, second, cloud.Order{}, http.StatusBadRequest},
		{http.MethodPost, cloud.PrimePath + of, second, cloud.Beat{Version: "2", Leaves: true}, http.StatusOK},
		{http.MethodPost, cloud.CommandsPath + of, second, cloud.Command{ID: "cmd_1", Act: "apply"}, http.StatusConflict},
		{http.MethodPost, cloud.PrimePath + of, first, cloud.Beat{Term: 2, Commands: true}, http.StatusOK},
		{http.MethodPost, cloud.CommandsPath + of, second, cloud.Command{ID: "cmd_1", Act: "apply"}, http.StatusOK},
		{http.MethodPost, cloud.PrimePath + of, first, cloud.Beat{Term: 2, Commands: true}, http.StatusOK},
		{http.MethodPost, cloud.PrimePath + of, first, cloud.Beat{Term: 2, Commands: true, Answers: []cloud.Answer{{ID: "cmd_1", Exit: new(int)}}}, http.StatusOK},
		{http.MethodGet, cloud.CommandsPath + of + "&id=cmd_1", second, nil, http.StatusOK},
		{http.MethodGet, cloud.CommandsPath + of + "&id=cmd_1", first, nil, http.StatusNotFound},
		{http.MethodDelete, cloud.CommandsPath + of + "&id=cmd_1", second, nil, http.StatusOK},
		{http.MethodPost, cloud.CommandsPath + of, second, cloud.Command{}, http.StatusBadRequest},
		{http.MethodPost, cloud.CommandsPath + of, bound, cloud.Command{ID: "cmd_2", Act: "apply"}, http.StatusForbidden},
		{http.MethodPost, cloud.HandBackPath + of, first, nil, http.StatusOK},
		{http.MethodPost, cloud.HeadPath + of, first, nil, http.StatusNotFound},
		{http.MethodGet, "/v1/nothing", first, nil, http.StatusNotFound},
	}) {
		raw, isText := c.body.(string)
		if !isText {
			raw = encoded(t, c.body)
		}
		r, err := http.NewRequestWithContext(t.Context(), c.method, hub+c.path, strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if c.token != "" {
			r.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != c.status {
			t.Errorf("%s %s answers %d and not %d: %s", c.method, c.path, resp.StatusCode, c.status, body)
		}
		at = append(at, string(body))
	}
	for what, holds := range map[string]string{"no event was found": `"did":"noted"`, "nothing says which part is not answered": "messages without where on item for a machine yet: ask satelle query without --server", "no machine was named prime": `"prime":true`, "the prime was given no command": `"commands":[{`, "the asker was given no exit code": `"exit":0`} {
		if !slices.ContainsFunc(at, func(line string) bool { return strings.Contains(line, holds) }) {
			t.Errorf("%s:\n%s", what, strings.Join(at, "\n"))
		}
	}
}

func TestTheServerSendsTheWorkOfAMachineToTheHub(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Idle = true
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	token := signedIn(t, server, hub, s.SignIn(server, cloudtest.Ann)).Token
	asked := map[string]float64{}
	for _, call := range web.Calls() {
		method, path, _ := strings.Cut(call, " ")
		for who, bearer := range map[string]string{"a machine": token, "a machine with another sign-in": "wrong", "a machine without a sign-in": ""} {
			r, err := http.NewRequestWithContext(t.Context(), method, server+strings.ReplaceAll(path, "{sum}", strings.Repeat("0a", 32))+"?factory=north", strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			if bearer != "" {
				r.Header.Set("Authorization", "Bearer "+bearer)
			}
			resp, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			var said cloud.Fault
			err = json.NewDecoder(resp.Body).Decode(&said)
			resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusMisdirectedRequest || !strings.Contains(said.Text, hub) || !strings.Contains(said.Text, "update satelle") {
				t.Errorf("%s is answered %d %q to %s: %v", who, resp.StatusCode, said.Text, call, err)
			}
		}
		asked[strings.TrimSuffix(path, "{sum}")] += 3
	}
	report := &large{Stage: s, t: t}
	testutil.Until(t, 10*time.Millisecond, "every call is in the metrics", func() bool {
		text := report.metrics()
		for route, calls := range asked {
			if metricIn(t, text, "satelle_request_seconds_count", route) != calls {
				return false
			}
		}
		return true
	}, report.metrics)
	for route := range asked {
		if n := metricIn(t, report.metrics(), "satelle_database_statements_total", route); n != 0 {
			t.Errorf("for %s the server ran %g statements", route, n)
		}
	}
}

func TestARemovedMachineLeavesThePagesTheActionsAndTheAnswersForAnAIClient(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	if n, err := c.at.Beat(t.Context(), "north", cloud.Beat{Version: "1", Offer: offertest.Of(`{"items":1}`)}); err != nil || !n.Prime {
		t.Fatalf("the first machine is not prime: %+v %v", n, err)
	}
	other := signedIn(t, c.server, c.hub, c.ann)
	n, err := other.Beat(t.Context(), "north", cloud.Beat{Version: "1", Offer: offertest.Of(`{"items":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	prime, gone := n.Hosts[0].ID, n.Hosts[1].ID
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.credentials SET machine = 'attic' WHERE id = "+fmt.Sprint(gone), "UPDATE cloud.hosts SET seen = seen - interval '10 hours', serves = seen - interval '10 hours' WHERE host = "+fmt.Sprint(gone))
	finds := func() []uint64 {
		t.Helper()
		hosts, err := c.at.Hosts(t.Context(), "north")
		c.north.must(err)
		return c.north.finds(query.Finder{Hosts: hosts, At: time.Now()}.Troubles(nil, nil, nil)...)
	}
	open := finds()
	if len(open) != 1 {
		t.Fatalf("the silent machine is %d actions", len(open))
	}
	session := connected(t, c.Stage, c.server, c.ann)
	seen := func() (in []bool) {
		t.Helper()
		for path, holds := range map[string]string{"machines": fmt.Sprintf(`id="machine-%d"`, gone), "status": fmt.Sprintf(`id="machine-%d"`, gone), "": fmt.Sprintf(`id="trouble-%d"`, open[0])} {
			in = append(in, strings.Contains(c.ann.Open(c.server+"/f/north/"+path).Body, holds))
		}
		text, fault := called(t, session, "machines", map[string]any{"factory": "north"})
		if fault {
			t.Fatalf("the client is answered %s", text)
		}
		return append(in, strings.Contains(text, "attic"))
	}
	testutil.Until(t, 100*time.Millisecond, "the silent machine is on every page, an action and in the answer", func() bool { return !slices.Contains(seen(), false) }, nil)
	removes := func(id int64) *browsertest.Page {
		view := fmt.Sprintf("/f/north/machines/machine-%d", id)
		return c.ann.Submit(c.ann.Open(c.server+view+"?remove=1"), view+"/remove", nil)
	}
	if page := removes(prime); page.Status != http.StatusConflict || !strings.Contains(page.Body, "is the lead and answers, so it cannot be removed") {
		t.Errorf("the removal of the prime is answered %d:\n%s", page.Status, page.Body)
	}
	if page := removes(gone); page.Status != http.StatusSeeOther {
		t.Fatalf("the removal is answered %d:\n%s", page.Status, page.Body)
	}
	if left := finds(); len(left) != 0 {
		t.Errorf("the removed machine is still %d actions", len(left))
	}
	testutil.Until(t, 100*time.Millisecond, "the removed machine is nowhere", func() bool { return !slices.Contains(seen(), true) }, nil)
}
