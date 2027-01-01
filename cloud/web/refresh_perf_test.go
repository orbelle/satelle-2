//go:build perf

package web_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/ledger"
)

func (l *large) wire(path string) (sent, got int, took time.Duration) {
	l.t.Helper()
	r, err := http.NewRequestWithContext(l.t.Context(), http.MethodGet, l.server+path, nil)
	if err != nil {
		l.t.Fatal(err)
	}
	r.AddCookie(l.browser.Cookie(l.server, "satelle-session"))
	r.Header.Set(pages.Sections, pages.Whole)
	asked, err := httputil.DumpRequestOut(r, true)
	if err != nil {
		l.t.Fatal(err)
	}
	began := time.Now()
	answer, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		l.t.Fatal(err)
	}
	defer answer.Body.Close()
	whole, err := httputil.DumpResponse(answer, true)
	if err != nil || answer.StatusCode != http.StatusOK {
		l.t.Fatal(answer.StatusCode, err)
	}
	return len(asked), len(whole), time.Since(began)
}

func TestTheCostOfOneAskingAC8(t *testing.T) {
	l := newLarge(t, manyEvents, manyStories)
	l.wire("/f/north/")
	for _, path := range []string{changes, "/f/north/", "/f/north/stories"} {
		var all []time.Duration
		var sent, got int
		for range 500 {
			var took time.Duration
			sent, got, took = l.wire(path)
			all = append(all, took)
		}
		slices.Sort(all)
		t.Logf("AC8: %s: %d bytes are sent and %d come back; half take less than %s, and 99 of 100 less than %s", path, sent, got, all[250], all[495])
	}
}

func spent() time.Duration {
	var u syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func TestTheLoadOfTwentyOpenPagesAC8(t *testing.T) {
	const (
		open  = 20
		beat  = 10 * time.Second
		whole = 10 * time.Minute
	)
	l := newLarge(t, manyEvents, manyStories)
	paths := []string{"/f/north/", "/f/north/needs", "/f/north/stories", "/f/north/stories/sto_00000000"}
	names := []string{"satelle_request_seconds_count", "satelle_request_seconds_sum", "satelle_database_statements_total", "satelle_database_rows_total", "satelle_database_seconds_total"}
	counted := []string{asking, "look"}
	for _, path := range paths {
		counted = append(counted, routes[path])
	}
	read := func() map[string]float64 {
		all := map[string]float64{}
		for _, route := range counted {
			for _, name := range names {
				all[name+route] = l.metric(name, route)
			}
		}
		return all
	}
	for _, path := range paths {
		l.fetch(path, "")
	}
	for _, each := range []time.Duration{0, time.Minute} {
		name := "nothing changing"
		if each != 0 {
			name = "a change each minute"
		}
		t.Run(name, func(t *testing.T) {
			var bytes [2]atomic.Int64
			before, cpu, end := read(), spent(), time.Now().Add(whole)
			done := make(chan error, open)
			for i := range open {
				go func() {
					done <- func() error {
						path := paths[i%len(paths)]
						get := func(path, tag string, kind int) (cost, error) {
							r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, l.server+path, nil)
							if err != nil {
								return cost{}, err
							}
							r.AddCookie(l.browser.Cookie(l.server, "satelle-session"))
							r.Header.Set(pages.Sections, pages.Whole)
							if tag != "" {
								r.Header.Set("If-None-Match", tag)
							}
							answer, err := http.DefaultTransport.RoundTrip(r)
							if err != nil {
								return cost{}, err
							}
							defer answer.Body.Close()
							body, err := io.ReadAll(answer.Body)
							bytes[kind].Add(int64(len(body)))
							if answer.StatusCode != http.StatusOK && answer.StatusCode != http.StatusNotModified {
								return cost{}, fmt.Errorf("%s answers %d", path, answer.StatusCode)
							}
							return cost{status: answer.StatusCode, body: string(body), tag: answer.Header.Get("ETag")}, err
						}
						time.Sleep(time.Duration(i) * beat / open)
						page, err := get(path, "", 1)
						if err != nil {
							return err
						}
						_, mark, _ := strings.Cut(page.body, `data-mark="`)
						mark, _, _ = strings.Cut(mark, `"`)
						for time.Sleep(beat); time.Now().Before(end); time.Sleep(beat) {
							said, err := get(changes, "", 0)
							if err != nil {
								return err
							}
							if next := markOf(t, said); next != mark {
								mark = next
								if page, err = get(path, page.tag, 1); err != nil {
									return err
								}
							}
						}
						return nil
					}()
				}()
			}
			events := 0
			if each != 0 {
				for time.Sleep(each / 2); time.Now().Before(end); time.Sleep(each) {
					l.events = ledger.Append(l.events, l.events[len(l.events)-1])
					cloudtest.Hold(t, l.Server, l.id, l.events[len(l.events)-1:])
					events++
				}
			}
			for range open {
				if err := <-done; err != nil {
					t.Error(err)
				}
			}
			used, after := spent()-cpu, read()
			for _, route := range counted {
				of := func(name string) float64 { return after[name+route] - before[name+route] }
				t.Logf("AC8: %s: %s: %g times in %.3f s; %g statements, %g rows and %.3f s of the database", name, route, of(names[0]), of(names[1]), of(names[2]), of(names[3]), of(names[4]))
			}
			t.Logf("AC8: %s: %d events; askings answered %d bytes and pages %d; server and clients together used %s of a processor in %s", name, events, bytes[0].Load(), bytes[1].Load(), used, whole)
			asked, pages := after[names[0]+asking]-before[names[0]+asking], 0.0
			for _, path := range paths {
				pages += after[names[0]+routes[path]] - before[names[0]+routes[path]]
			}
			if most := float64(open * (events + 1)); asked < 1100 || asked > 1200 || pages > most || pages < most*0.9 {
				t.Errorf("AC8: %s: %g askings and %g pages", name, asked, pages)
			}
		})
	}
}
