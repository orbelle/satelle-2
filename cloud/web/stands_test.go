package web_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func (c *club) hubTells() {
	c.t.Helper()
	hub, err := store.OpenHub(c.t.Context(), c.Hub, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	defer hub.Close()
	took := 1.5
	if err := hub.Tell(c.t.Context(), cloud.Copy{Health: cloud.Health{Name: cloud.HubName, Version: "2.0.0", Commit: "abc", Machine: "box-7", Database: true},
		Vitals: cloud.Vitals{Started: time.Now(), DatabaseMS: &took, Errors: []cloud.Errors{{Route: "GET /v1/head", Shows: "SQLSTATE 57014", Count: 3}}}, ID: "box-7 at 10.1.2.3:80"}); err != nil {
		c.t.Fatal(err)
	}
}

func asksServices(t *testing.T, server, factory, bearer string) (status int, a cloud.Services) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server+cloud.ServicesPath+"?"+url.Values{"factory": {factory}}.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	answer, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	if err := json.NewDecoder(answer.Body).Decode(&a); err != nil {
		t.Fatal(err)
	}
	return answer.StatusCode, a
}

func aHub(t *testing.T, does http.HandlerFunc) string {
	t.Helper()
	hub := httptest.NewServer(does)
	t.Cleanup(hub.Close)
	return hub.URL
}

func saysHealth(w io.Writer, name string) {
	json.NewEncoder(w).Encode(cloud.Health{Name: name})
}

func TestAHubThatDoesNotAnswerIsGivenAsThatWithTheRestOfTheAnswer(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	c.hubTells()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	const late = 200 * time.Millisecond
	well := aHub(t, func(w http.ResponseWriter, _ *http.Request) { saysHealth(w, cloud.HubName) })
	_, want := asksServices(t, c.server, "north", c.at.Token)
	if len(want.Copies) != 1 || want.Copies[0].Name != cloud.HubName || want.Factory != "north" {
		t.Fatalf("the answer is %+v", want)
	}
	for _, hub := range []struct {
		what, at string
		answers  bool
		least    time.Duration
	}{
		{"answers late", aHub(t, func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(late)
			saysHealth(w, cloud.HubName)
		}), true, late},
		{"has no database", aHub(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			saysHealth(w, cloud.HubName)
		}), true, 0},
		{"hangs", aHub(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }), false, 0},
		{"is closed", closed.URL, false, 0},
		{"is another program", aHub(t, func(w http.ResponseWriter, _ *http.Request) { saysHealth(w, cloud.ServerName) }), false, 0},
		{"leads elsewhere", aHub(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, well+cloud.HealthPath, http.StatusFound)
		}), false, 0},
		{"is the server itself", "", false, 0},
	} {
		status, got := asksServices(t, c.StartServer(cloudtest.Ann, hub.at).URL, "north", c.at.Token)
		switch said := got.Hub; {
		case hub.at == "":
			if !said.Own || said.Answers != nil || said.MS != nil {
				t.Errorf("when the server does the work of the hub, the hub is given as %+v", said)
			}
		case said.Own || said.Answers == nil || *said.Answers != hub.answers || (said.MS != nil) != hub.answers || hub.answers && *said.MS < cloud.Milliseconds(hub.least):
			t.Errorf("a hub that %s is given as %+v", hub.what, said)
		}
		if got.Hub = want.Hub; status != http.StatusOK || !reflect.DeepEqual(got, want) {
			t.Errorf("with a hub that %s the answer is %d %+v, and not %+v", hub.what, status, got, want)
		}
	}
}

func TestPagesAreAnsweredWhileAIClientsWaitForAHubThatHangs(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	came := make(chan struct{})
	hangs := aHub(t, func(_ http.ResponseWriter, r *http.Request) {
		came <- struct{}{}
		<-r.Context().Done()
	})
	c := counterAt(t, s, s.StartServer(cloudtest.Ann, hangs).URL, s.StartHub().URL).caller()
	var calls []<-chan ended
	for range 8 {
		calls = append(calls, c.waits(object{"factories": []string{"north"}, "parts": object{"services": object{}}}))
	}
	for range calls {
		<-came
	}
	page := c.browser.Open(c.server + "/f/north/now")
	for _, call := range calls {
		select {
		case <-call:
			t.Fatal("the page came only when a call had ended")
		default:
		}
	}
	if page.Status != http.StatusOK {
		t.Errorf("the page is answered %d\n%s", page.Status, page.Body)
	}
	for _, call := range calls {
		if got := (<-call); got.fault {
			t.Errorf("a call that waited for the hub is answered %s", got.text)
		}
	}
}

func TestAReadThatGetsNoTurnAfterItAskedTheHubEndsAsBusy(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	came, answers := make(chan struct{}, 1), make(chan struct{})
	hub := aHub(t, func(w http.ResponseWriter, r *http.Request) {
		came <- struct{}{}
		select {
		case <-answers:
			saysHealth(w, cloud.HubName)
		case <-r.Context().Done():
		}
	})
	c := counterAt(t, s, s.StartServer(cloudtest.Ann, hub).URL, s.StartHub().URL).caller()
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	refused := make(chan int, 100)
	call := c.waits(object{"factories": []string{"north"}, "parts": object{"services": object{}, "overview": object{}}})
	<-came
	for range cap(refused) {
		body, _ := io.Pipe()
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.server+"/oauth/register", body)
		if err != nil {
			t.Fatal(err)
		}
		r.ContentLength = 1 << 20
		go func() {
			if answer, err := http.DefaultClient.Do(r); err == nil {
				answer.Body.Close()
				refused <- answer.StatusCode
			}
		}()
	}
	if status := <-refused; status != http.StatusServiceUnavailable {
		t.Fatalf("a request beyond all turns is answered %d", status)
	}
	close(answers)
	if got := <-call; !got.fault || got.text != "The server is busy. Ask again in a few seconds." {
		t.Errorf("a read without a turn is answered %s", got.text)
	}
}

func TestWhoeverSeesAFactoryReadsHowTheServicesDoAndNobodyElse(t *testing.T) {
	t.Parallel()
	c, pair := newChecked(t)
	c.hubTells()
	check, reader, follower := c.check(pair), c.reader(c.readerKey("looker")), c.member("bob", "follower")
	_, want := asksServices(t, c.server, "north", c.at.Token)
	if len(want.Copies) != 1 {
		t.Fatalf("the machine is answered %+v", want)
	}
	byCookie := func(b *browsertest.Browser) func(string) (int, cloud.Services) {
		return func(factory string) (int, cloud.Services) {
			t.Helper()
			page := b.Open(c.server + cloud.ServicesPath + "?factory=" + factory)
			var a cloud.Services
			if err := json.Unmarshal([]byte(page.Body), &a); err != nil {
				t.Fatalf("%v\n%s", err, page.Body)
			}
			return page.Status, a
		}
	}
	byBearer := func(bearer string) func(string) (int, cloud.Services) {
		return func(factory string) (int, cloud.Services) {
			t.Helper()
			return asksServices(t, c.server, factory, bearer)
		}
	}
	const ok, gone, unknown = http.StatusOK, http.StatusNotFound, http.StatusUnauthorized
	for _, who := range []struct {
		name           string
		asks           func(string) (int, cloud.Services)
		north, nowhere int
		south          int
	}{
		{"a machine", byBearer(c.at.Token), ok, gone, ok},
		{"a check with its cookie", byCookie(check), ok, gone, gone},
		{"a check with its session", byBearer(c.sessionOf(check)), ok, gone, gone},
		{"a reader with its cookie", byCookie(reader), ok, gone, gone},
		{"a reader with its session", byBearer(c.sessionOf(reader)), ok, gone, gone},
		{"a member who only follows", byCookie(follower), gone, gone, gone},
		{"nobody", byBearer(""), unknown, unknown, unknown},
		{"a made-up machine", byBearer("made-up"), unknown, unknown, unknown},
		{"a made-up check", byBearer(cloud.CheckMark + "made-up"), unknown, unknown, unknown},
		{"a made-up reader", byBearer("reader.made-up"), unknown, unknown, unknown},
	} {
		for factory, wants := range map[string]int{"north": who.north, "south": who.south, "nowhere": who.nowhere, "": who.nowhere} {
			status, got := who.asks(factory)
			if status != wants {
				t.Errorf("%s is answered %d for the factory %q, and not %d", who.name, status, factory, wants)
			}
			if wants == ok && (got.Factory != factory || !reflect.DeepEqual(got.Copies, want.Copies)) || wants != ok && !reflect.DeepEqual(got, cloud.Services{}) {
				t.Errorf("%s reads for the factory %q %+v", who.name, factory, got)
			}
		}
	}
}
