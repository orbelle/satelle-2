package pages_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"

	kept "github.com/orbelle/satelle/v2/cloud/store"
)

func (w *world) versions() map[string]int64 {
	w.t.Helper()
	h := &w.source.held
	h.mu.Lock()
	defer h.mu.Unlock()
	rows, err := h.conn.Query(w.t.Context(), "SELECT section, version FROM cloud.live_sections WHERE factory = $1", h.of["fac_1"])
	w.must(err)
	all, name, version := map[string]int64{}, "", int64(0)
	_, err = pgx.ForEachRow(rows, []any{&name, &version}, func() error {
		all[name] = version
		return nil
	})
	w.must(err)
	return all
}

var versioned = regexp.MustCompile(` data-version="([^"]*)"| data-mark="[^"]*"`)

func (w *world) sections(of map[string]string) (all, tokens map[string]string) {
	w.t.Helper()
	w.page(home)
	all, tokens = map[string]string{}, map[string]string{}
	var mu sync.Mutex
	var open sync.WaitGroup
	for section, path := range of {
		open.Go(func() {
			rec := w.get(path)
			body := rec.Body.String()
			mu.Lock()
			defer mu.Unlock()
			before, rest, _ := strings.Cut(between(body, "<main", "</main>"), `<nav class="views"`)
			menu, after, _ := strings.Cut(rest, "</nav>")
			if token := versioned.FindStringSubmatch(after); token != nil {
				tokens[section] = token[1]
			}
			after = versioned.ReplaceAllString(after, "")
			after, rest, _ = strings.Cut(after, `<nav class="labels"`)
			tags, end, _ := strings.Cut(rest, "</nav>")
			if all[section] = fmt.Sprint(rec.Code, before, after, end); section == "active" {
				all["menu"] = versioned.ReplaceAllString(menu, "") + tags
				tokens["menu"] = versioned.FindStringSubmatch(menu)[1]
			}
		})
	}
	open.Wait()
	return all, tokens
}

func (w *world) isDue(part, token string) bool {
	w.t.Helper()
	var said struct{ Due []string }
	w.must(json.Unmarshal(w.get(home+"changes?now=1&"+part+"="+token).Body.Bytes(), &said))
	return slices.Equal(said.Due, []string{part})
}

func TestNoSectionChangesWithoutANewVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := varied(t)
		events := w.source.events["fac_1"]
		shown := map[string]string{"active": home, "needs": needs, "stories": listed + "?ended=1", "inbox": home + "inbox", "epics": epics, "performance": performance, "flows": workflows, "settings": wanted,
			"tasks": tasks, "machines": plants, "agents": home + "agents", "status": standing, "members": membersAt}
		for _, id := range []string{"sto_1", "sto_4", "sto_song", "tsk_1", "ask_1"} {
			shown[kept.SectionOf(id)] = listed + "/" + id
		}
		reaches := func(n int) {
			w.source.mu.Lock()
			w.source.events["fac_1"] = slices.Clone(events[:n])
			w.source.mu.Unlock()
		}
		times, changed := map[string]int{}, map[string]int{}
		var before, tokens map[string]string
		at := 0
		for n := 2; n <= len(events); n++ {
			e := events[n-1]
			if times[e.Operation]++; times[e.Operation] > 2 {
				continue
			}
			if at != n-1 {
				reaches(n - 1)
				before, tokens = w.sections(shown)
			}
			versions := w.versions()
			reaches(n)
			after, next := w.sections(shown)
			at = n
			for section, version := range w.versions() {
				if version < versions[section] {
					t.Errorf("event %d (%s) sets the version of %s from %d back to %d", n, e.Operation, section, versions[section], version)
				}
			}
			now := w.versions()
			for section := range after {
				if after[section] == before[section] {
					continue
				}
				if changed[section]++; now[section] <= versions[section] {
					t.Errorf("event %d (%s of %q) changes %s, whose version stays %d:\n%s", n, e.Operation, e.Subject, section, now[section], apart(before[section], after[section]))
				}
			}
			for section, token := range tokens {
				part := "content"
				if section == "menu" {
					part = section
				}
				if due := w.isDue(part, token); !due && after[section] != before[section] || due && maps.Equal(now, versions) {
					t.Errorf("after event %d (%s of %q) an open page is told that %s is due: %t", n, e.Operation, e.Subject, section, due)
				}
			}
			before, tokens = after, next
		}
		if len(changed) < len(shown)/2 {
			t.Errorf("the events change only %v", changed)
		}
		t.Logf("%d events of %d kinds change %v", len(events), len(times), changed)
		time.Sleep(time.Hour)
	})
}

func apart(a, b string) string {
	from := 0
	for from < min(len(a), len(b)) && a[from] == b[from] {
		from++
	}
	part := func(s string) string { return s[max(0, from-80):min(len(s), from+160)] }
	return part(a) + "\nand then\n" + part(b)
}
