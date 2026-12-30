package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mxschmitt/playwright-go"

	"github.com/orbelle/satelle/v2/cloud"
)

const listed = `.list [data-id^="sto_"]`

var (
	refreshes = regexp.MustCompile(`/changes(\?|$)`)
	queries   = regexp.MustCompile(`\?\S*`)
)

type view struct {
	name, path string
	shows      []string
}

func (at target) pages(b *browser, session *http.Cookie, tell func(name string, took time.Duration, err error) bool) error {
	most := playwright.Float(float64(at.limit) / float64(time.Millisecond))
	tabs, err := b.chromium.NewContext()
	if err != nil {
		return plain(err)
	}
	tabs.SetDefaultTimeout(*most)
	tabs.SetDefaultNavigationTimeout(*most)
	if err := tabs.AddCookies([]playwright.OptionalCookie{{Name: session.Name, Value: session.Value, URL: playwright.String(at.server + "/")}}); err != nil {
		return errors.New("the browser does not take the session")
	}
	if err := tabs.Route(refreshes, func(r playwright.Route) { r.Abort() }); err != nil {
		return plain(err)
	}
	tab, err := tabs.NewPage()
	if err != nil {
		return plain(err)
	}
	home := cloud.PageOf(at.factory)
	story := ""
	for _, v := range []view{
		{"Active", home, []string{"nav.views .count", ".entries .group h2 .count"}},
		{"Stories", home + "stories?ended=1", []string{".picked > .count", listed}},
		{"Machines", home + "machines", []string{"h1 .count", ".group table.rows tbody tr"}},
	} {
		took, err := at.open(tab, v)
		if tell(v.name, took, err) && v.name == "Stories" {
			if story, err = tab.Locator(listed).First().GetAttribute("data-id"); err != nil {
				return plain(err)
			}
		}
	}
	if story == "" {
		tell("the page of a story", 0, errors.New("it was not tried, because Stories did not show one"))
		return nil
	}
	took, err := at.open(tab, view{"the page of a story", home + cloud.StoryAt(story), []string{"h1.item-title", `#ledger tr[id^="e"]`}})
	tell("the page of a story", took, err)
	return nil
}

func (at target) open(tab playwright.Page, v view) (took time.Duration, err error) {
	began := time.Now()
	answer, err := tab.Goto(at.server+v.path, playwright.PageGotoOptions{WaitUntil: playwright.WaitUntilStateDomcontentloaded})
	switch {
	case errors.Is(err, playwright.ErrTimeout):
		return 0, fmt.Errorf("%s took longer than the limit of %s", v.path, at.limit)
	case err != nil:
		return 0, fmt.Errorf("%s does not open: %w", v.path, plain(err))
	}
	asked, err := url.Parse(at.server + v.path)
	if err != nil {
		return 0, err
	}
	came, err := url.Parse(tab.URL())
	if err != nil {
		return 0, err
	}
	switch {
	case came.Host != asked.Host || came.Path != asked.Path:
		return 0, fmt.Errorf("%s leads to %s://%s%s, which says: %s", v.path, came.Scheme, came.Host, came.EscapedPath(), said(tab, "main", "body"))
	case answer.Status() != http.StatusOK:
		return 0, fmt.Errorf("%s answers %d: %s", v.path, answer.Status(), said(tab, "main", "body"))
	}
	for _, unready := range []string{"[data-reading]", ".entries > p.tone-held[role=status]"} {
		if n, err := tab.Locator(unready).Count(); err != nil {
			return 0, plain(err)
		} else if n != 0 {
			return 0, fmt.Errorf("%s says: %s", v.path, said(tab, unready))
		}
	}
	for _, data := range v.shows {
		shown, err := tab.Locator(data).First().IsVisible()
		if err != nil {
			return 0, plain(err)
		}
		if !shown {
			return 0, fmt.Errorf("%s does not show %s, and says: %s", v.path, data, said(tab, "main", "body"))
		}
	}
	if took = time.Since(began); at.limit > 0 && took > at.limit {
		return took, fmt.Errorf("%s took %s, longer than the limit of %s", v.path, took.Round(time.Millisecond), at.limit)
	}
	return took, nil
}

func said(tab playwright.Page, places ...string) string {
	for _, place := range places {
		if n, err := tab.Locator(place).Count(); err != nil || n == 0 {
			continue
		}
		if text, err := tab.Locator(place).First().InnerText(); err == nil && strings.TrimSpace(text) != "" {
			return short(text)
		}
	}
	return "nothing"
}

func plain(err error) error {
	first, _, _ := strings.Cut(err.Error(), "\n")
	return errors.New(short(queries.ReplaceAllString(first, "")))
}
