//go:build !race

package server_test

import (
	"encoding/json"
	"fmt"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/server"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestFactoryHomeAC4AC5(t *testing.T) {
	data := appliedVolume(t)
	titles := []string{"s1", "s2", "s3", "s4", "s5", "s6", "s7"}
	raise(t, data, titles...)
	e := newEnv(t, data, func(c *server.Config) { c.LongPoll = 2 * time.Second })
	bobS := e.session(bob)
	resp, body := e.get("/f/satelle-2-factory", nil, bobS)
	if resp.StatusCode != 200 {
		t.Fatalf("AC4: %s\n%s", resp.Status, body)
	}
	for _, want := range []string{"In progress (0)", "Held and parked (0)", "Approvals waiting (0)", "Next (5 of 7 queued)", "+2 more queued", "0 running", "7 queued", "s1", "s5"} {
		if !strings.Contains(body, want) {
			t.Errorf("AC4: home lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<td>s6") {
		t.Errorf("AC4: more than five queued stories are rows:\n%s", body)
	}
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	last := s.Events[len(s.Events)-1]
	m := seqHead.FindStringSubmatch(body)
	if m == nil || m[1] != fmt.Sprint(last.Sequence) || m[2] != last.Hash {
		t.Errorf("AC4/AC5: the page does not show the head it was built at (%d %s): %v", last.Sequence, last.Hash, m)
	}
	if !strings.Contains(body, `<a href="/f/satelle-2-factory">Reload</a>`) {
		t.Errorf("AC5: no reload link:\n%s", body)
	}
	if !strings.Contains(body, `data-live="/f/satelle-2-factory/head"`) || !strings.Contains(body, fmt.Sprintf(`data-seq="%d"`, last.Sequence)) || !strings.Contains(body, "/static/js/live.") {
		t.Errorf("AC5: the page does not carry its long poll:\n%s", body)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Errorf("AC5: CSP %q", csp)
	}

	poll := func(after uint64) (time.Duration, server.Head) {
		start := time.Now()
		resp, body := e.get(fmt.Sprintf("/f/satelle-2-factory/head?after=%d", after), nil, bobS)
		var h server.Head
		if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &h) != nil {
			t.Fatalf("AC5: head poll: %s %q", resp.Status, body)
		}
		return time.Since(start), h
	}
	if took, h := poll(last.Sequence); took < 2*time.Second || h.Seq != last.Sequence || h.Head != last.Hash {
		t.Errorf("AC5: an unmoved head answered after %s with %+v", took, h)
	}
	type answer struct {
		took time.Duration
		head server.Head
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		start := time.Now()
		req, _ := http.NewRequest("GET", fmt.Sprintf("%s/f/satelle-2-factory/head?after=%d", e.ts.URL, last.Sequence), nil)
		req.AddCookie(bobS)
		var a answer
		var resp *http.Response
		if resp, a.err = noRedirect.Do(req); a.err == nil {
			a.err = json.NewDecoder(resp.Body).Decode(&a.head)
			resp.Body.Close()
		}
		a.took = time.Since(start)
		done <- a
	}()
	raise(t, data, "s8")
	a := <-done
	if a.err != nil || a.head.Seq <= last.Sequence || a.took >= 2*time.Second {
		t.Errorf("AC5: the poll did not answer when the head moved: %+v", a)
	}
	if took, h := poll(0); h.Seq <= last.Sequence || took > time.Second {
		t.Errorf("AC5: a stale poll did not answer at once: %+v", h)
	}
	live, err := os.ReadFile(filepath.Join("..", "web", "assets", "static", "js", "live.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"data-live", "?after=", "DOMParser"} {
		if !strings.Contains(string(live), want) {
			t.Errorf("AC5: live.js lacks %q", want)
		}
	}
}

func TestAC3AC8TheHeadPollUpdatesTheDriverPanel(t *testing.T) {
	data := appliedVolume(t)
	raise(t, data, "s1")
	e := newEnv(t, data, func(c *server.Config) { c.LongPoll = 10 * time.Second })
	bobS := e.session(bob)
	resp, body := e.get("/f/satelle-2-factory", nil, bobS)
	m := regexp.MustCompile(`data-seq="(\d+)"`).FindStringSubmatch(body)
	if resp.StatusCode != 200 || m == nil || !strings.Contains(body, "No driver is reporting") {
		t.Fatalf("AC3: %s\n%s", resp.Status, body)
	}
	moved := make(chan server.Head, 1)
	go func() {
		_, body := e.get("/f/satelle-2-factory/head?after="+m[1], nil, bobS)
		var h server.Head
		_ = json.Unmarshal([]byte(body), &h)
		moved <- h
	}()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := f.ClaimDriver("satelle", factory.DriverClaim{Host: "nuc", Version: "2.1.0", Commit: strings.Repeat("ab", 20),
		Report: &factory.DriverStatus{Build: "release", Agents: []factory.ReportedAgent{{Agent: "claude", Availability: "available"}}}}); err != nil {
		t.Fatal(err)
	}
	h := <-moved
	if took := time.Since(start); fmt.Sprint(h.Seq) == m[1] || took >= 5*time.Second {
		t.Fatalf("AC3: the head poll answered %+v after %s", h, took)
	}
	_, body = e.get("/f/satelle-2-factory", nil, bobS)
	for _, want := range []string{fmt.Sprintf(`data-seq="%d"`, h.Seq), "version</dt><dd>2.1.0", "build</dt><dd>release", "commit</dt><dd>" + strings.Repeat("ab", 6),
		`<td class="name">claude</td><td class="name tone-running">available</td>`} {
		if !strings.Contains(body, want) {
			t.Errorf("AC8: after the head moved the page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "No driver is reporting") {
		t.Errorf("AC8: the driver panel still warns after the report:\n%s", body)
	}
	live, err := os.ReadFile(filepath.Join("..", "web", "assets", "static", "js", "live.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"querySelector('main[data-live]')", "main.innerHTML = next.innerHTML", "String(head.seq) !== seq", "return redraw()"} {
		if !strings.Contains(string(live), want) {
			t.Errorf("AC3: live.js does not redraw the panels in place: lacks %q", want)
		}
	}
	if strings.Contains(string(live), "location.reload") {
		t.Error("AC3: live.js reloads the whole page")
	}
}
