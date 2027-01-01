package pages_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	waits   = "Waiting for the server."
	noReply = "The server does not answer."
	unknown = noReply + " It is not known whether this was done."
	refusal = "This page is not for you."

	watched = `window.watch = again => {
		const stop = window.stop.bind(window), frame = () => new Promise(requestAnimationFrame);
		let now = 0;
		window.slow = true;
		window.seen = [];
		window.over = 0;
		window.stop = () => { over = now; stop(); };
		addEventListener('click', async event => {
			const until = async at => {
				const wait = at - now;
				now = at;
				await tick(wait);
				await frame();
				await frame();
				const line = document.querySelector('.taken'), box = line && line.getBoundingClientRect();
				const shown = box && box.height > 10 && box.top >= 0 && box.left >= 0 && box.bottom <= innerHeight && box.right <= innerWidth;
				seen.push(shown ? line.textContent : '');
				if (again && !over) event.target.click();
			};
			await frame();
			await until(200);
			await fetch('/arrived');
			await until(4900);
			await until(5000);
			for (let at = 10000; !over && at <= 120000; at += 5000) await until(at);
			if (!over) stop();
			window.ended = true;
		}, {capture: true, once: true});
	}`
)

type mute struct {
	*browsertest.Chromium
	w    *world
	base string
	came chan struct{}

	mu     sync.Mutex
	silent chan struct{}
	fault  int
	asked  []string
	each   []string

	whileSilent []string
}

func (w *world) mute(width int, switches ...string) *mute {
	w.t.Helper()
	m := &mute{w: w, came: make(chan struct{}, 10)}
	mux := http.NewServeMux()
	mux.Handle(assets.Prefix, assets.Handler())
	mux.HandleFunc("/arrived", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-m.came:
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("/release", func(http.ResponseWriter, *http.Request) {
		m.whileSilent = m.every()
		m.answers(true)
	})
	mux.HandleFunc("/f/", func(rw http.ResponseWriter, r *http.Request) {
		clicked := r.Header.Get(pages.Refreshes) == "" && r.Header.Get(pages.Sections) == ""
		m.mu.Lock()
		if clicked {
			m.asked = append(m.asked, r.Method+" "+r.URL.RequestURI())
		}
		m.each = append(m.each, r.Method+" "+r.URL.RequestURI())
		silent, fault := m.silent, m.fault
		m.mu.Unlock()
		if silent == nil {
			w.handler.ServeHTTP(rw, r)
			return
		}
		if clicked {
			m.came <- struct{}{}
		}
		io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-silent:
			if fault != 0 {
				http.Error(rw, refusal, fault)
				return
			}
			w.handler.ServeHTTP(rw, r)
		}
	})
	ts := httptest.NewServer(mux)
	w.t.Cleanup(ts.Close)
	m.base, m.Chromium = ts.URL, browsertest.NewChromium(w.t, switches...)
	m.Before(clock)
	m.Before(watched)
	m.Look(width, 740, "light", "reduce")
	return m
}

func (m *mute) shows(path string) {
	m.w.t.Helper()
	m.answers(true)
	m.Open(m.base + path)
	m.Wait("document.activeElement.matches('.item-title')")
	m.Run("window.line = document.querySelector('.taken')", nil)
	m.requests()
}

func (m *mute) answers(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.silent != nil {
		close(m.silent)
		m.silent = nil
	}
	if !on {
		m.silent = make(chan struct{})
	}
}

func (m *mute) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	asked := m.asked
	m.asked = nil
	return asked
}

func (m *mute) silence(again bool, click func()) (over float64) {
	m.w.t.Helper()
	m.Run(fmt.Sprintf("watch(%t)", again), nil)
	m.answers(false)
	click()
	m.Wait("window.ended")
	m.Run("over / 1000", &over)
	return over
}

func (m *mute) said(what, later string) {
	m.w.t.Helper()
	var seen []string
	m.Run("seen", &seen)
	for i, text := range seen {
		want := later
		if i < 2 {
			want = waits
		}
		if text != want {
			m.w.t.Fatalf("%s: after 0.2, 4.9, 5, 10 and more seconds the page says %q", what, seen)
		}
	}
	same := false
	if m.Run("Boolean(line) && line === document.querySelector('.taken[role=status]')", &same); !same {
		m.w.t.Errorf("%s: a screen reader does not follow the line from before the click", what)
	}
}

func TestALinkIsShownAsTakenAndCanBeTriedAgainWhileTheServerIsSilent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.asks("sto_2", permit)
	m := w.mute(1200)
	for what, click := range map[string]func(){
		"a link of the menu": func() { m.Click(`.views a[href$="/needs"]`) },
		"the search":         func() { m.Press("Enter") },
	} {
		m.shows(needs + "?open=sto_2")
		var before, after int
		m.Run("history.length", &before)
		if what == "the search" {
			m.Run("document.querySelector('.find input').focus()", nil)
			m.Type("ink & paper")
		}
		if m.silence(false, click) == 0 {
			t.Errorf("%s: the page never stops waiting", what)
		}
		m.said(what, noReply+" Try again")
		if what == "a link of the menu" {
			stands := false
			if m.Run("document.querySelector('#main h1').textContent === 'Actions' && Boolean("+bare+") && !document.querySelector('.item-title')", &stands); !stands {
				t.Errorf("%s: once the page stopped waiting, the view that was clicked is not shown", what)
			}
		}
		first := m.requests()
		m.answers(true)
		m.Click(".taken a")
		if len(first) != 1 {
			t.Fatalf("%s: one click asked for %q", what, first)
		}
		address := strings.TrimPrefix(first[0], "GET ")
		m.Wait("location.pathname + location.search === " + quoted(address) + " && document.querySelector('.taken').textContent === ''")
		if again := m.requests(); !slices.Equal(again, first) {
			t.Errorf("%s: the click asked for %q, and trying again for %q", what, first, again)
		}
		m.Run("history.length", &after)
		if after == before {
			t.Errorf("%s: the history had %d entries, and has %d", what, before, after)
		}
		m.Run("history.back()", nil)
		m.Wait("document.querySelector('.to-items') && document.querySelector('.taken').textContent === ''")
	}
}

func TestAFormIsSentOnceAndKeepsWhatWasTypedWhileTheServerIsSilent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	m := w.mute(360)
	m.shows(needs + "?open=sto_1")
	m.Choose(picked, onDisk(t, "notes.txt", []byte("dry ink")))
	m.Wait(lineText + ".length === 1")
	m.Click(".reply fieldset label:nth-child(3) input")
	m.Click(".reply textarea")
	m.Type("it is for a poster")
	const button = ".reply p button[type=submit]"
	const shown = "[document.title, ...document.querySelectorAll('#main *'), 'marked', ...document.querySelectorAll('.views [aria-current]')]"
	m.Run("window.were = "+shown+", true", nil)
	over := m.silence(true, func() { m.Click(button) })
	same := false
	if m.Run("(now => now.length === were.length && now.every((e, i) => e === were[i]))("+shown+")", &same); !same {
		t.Error("while the answer is awaited, the page is not the one with the form")
	}
	m.said("an answer", unknown+" See the page as it is now")
	if sent := m.requests(); over == 0 || len(sent) != 1 || !strings.HasPrefix(sent[0], "POST ") {
		t.Errorf("the clicks on the button sent %q before the page stopped waiting after %v seconds", sent, over)
	}
	var kept struct {
		Reason, Option, Leads, Target string
		Files                         []string
	}
	m.Run(`({Reason: document.querySelector('.reply textarea').value, Option: document.querySelector('.reply label:has(:checked)').textContent,
		Leads: document.querySelector('.taken a').href, Target: document.querySelector('.taken a').target,
		Files: [...document.querySelector('`+picked+`').files].map(f => f.name)})`, &kept)
	if kept.Reason != "it is for a poster" || !strings.Contains(kept.Option, "Red") || !slices.Equal(kept.Files, []string{"notes.txt"}) {
		t.Errorf("after no answer came, the form holds %+v", kept)
	}
	at := ""
	if m.Run("document.URL", &at); kept.Leads != at || kept.Target != "_blank" {
		t.Errorf("on %s the message leads to %s in %q", at, kept.Leads, kept.Target)
	}
	for _, theme := range []string{"light", "dark"} {
		m.Run("document.documentElement.setAttribute('data-theme', '"+theme+"')", nil)
		var faint []string
		if m.Run(fmt.Sprintf(browsertest.Unreadable, ".taken, .taken a"), &faint); len(faint) != 0 {
			t.Errorf("in the %s theme these are below 4.5:1: %q", theme, faint)
		}
	}
	m.answers(true)
	m.Click(button)
	m.Wait("!document.querySelector('.reply')")
	if len(w.source.acts) != 1 || w.last().Reason != kept.Reason {
		t.Errorf("after a new click, stored are %+v", w.source.acts)
	}
}

func TestALongUploadIsNotCutOffWhenAFormWithoutFilesWouldBe(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	m := w.mute(1200)
	m.shows(needs + "?open=sto_1")
	m.Click(".reply textarea")
	m.Type("see the file")
	m.Choose(picked, onDisk(t, "large.bin", make([]byte, 3<<20)))
	m.Wait(lineText + ".length === 1")
	if over := m.silence(false, func() { m.Click(".reply p button[type=submit]") }); over < 60 {
		t.Errorf("the page stops an upload of 3 MiB after %v seconds", over)
	}
}
