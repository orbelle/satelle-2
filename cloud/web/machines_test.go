package web_test

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func TestMachinesGetTheSameAnswersFromTheServerAsFromTheHub(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, "").URL
	b := s.SignIn(server, cloudtest.Ann)
	first, second, bound := signedIn(t, server, hub, b).Token, signedIn(t, server, hub, b).Token, signedIn(t, server, hub, b).Token
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.credentials SET factory = 'elsewhere' WHERE id = (SELECT max(id) FROM cloud.credentials)")
	events := cloudtest.Ledger(3, "{}")
	large := `{"version":"` + strings.Repeat("x", 1<<20) + `"}`
	changing := regexp.MustCompile(`"(id|seen|milliseconds)":("[^"]*"|\d+)`)

	type call struct {
		method, path, token string
		body                any
		status              int
	}
	answers := func(address, factory string) (got []string) {
		of := "?factory=" + factory
		for _, c := range []call{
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
			{http.MethodPost, cloud.EventsPath + of, first, events[2:], http.StatusConflict},
			{http.MethodPost, cloud.EventsPath + of, first, events[1:], http.StatusOK},
			{http.MethodPost, cloud.EventsPath + of, first, events[1:], http.StatusOK},
			{http.MethodPost, cloud.EventsPath + of, second, events[1:], http.StatusPreconditionFailed},
			{http.MethodPost, cloud.EventsPath + of + "&term=x", first, events[1:], http.StatusBadRequest},
			{http.MethodGet, cloud.EventsPath + of + "&after=1", second, nil, http.StatusOK},
			{http.MethodGet, cloud.EventsPath + of + "&after=x", second, nil, http.StatusBadRequest},
			{http.MethodGet, cloud.HeadPath + of, second, nil, http.StatusOK},
			{http.MethodGet, cloud.HostsPath + of, second, nil, http.StatusOK},
			{http.MethodPost, cloud.OrdersPath + of, second, cloud.Order{ID: "ord_1", What: "status"}, http.StatusOK},
			{http.MethodPost, cloud.OrdersPath + of, second, cloud.Order{}, http.StatusBadRequest},
			{http.MethodPost, cloud.HandBackPath + of, first, nil, http.StatusOK},
			{http.MethodPost, cloud.HeadPath + of, first, nil, http.StatusNotFound},
			{http.MethodGet, "/v1/nothing", first, nil, http.StatusNotFound},
		} {
			raw, isText := c.body.(string)
			if !isText {
				raw = encoded(t, c.body)
			}
			r, err := http.NewRequestWithContext(t.Context(), c.method, address+c.path, strings.NewReader(raw))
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
				t.Errorf("%s %s%s answers %d and not %d: %s", c.method, address, c.path, resp.StatusCode, c.status, body)
			}
			said := changing.ReplaceAllString(strings.ReplaceAll(string(body), factory, "FACTORY"), `"$1":0`)
			got = append(got, fmt.Sprintf("%s %s %d %s %s", c.method, strings.ReplaceAll(c.path, factory, "FACTORY"), resp.StatusCode, resp.Header.Get("Content-Type"), said))
		}
		return got
	}
	of, at := answers(hub, "north"), answers(server, "south")
	for i := range of {
		if of[i] != at[i] {
			t.Errorf("the hub answers\n%s\nand the server\n%s", of[i], at[i])
		}
	}
	if !slices.ContainsFunc(at, func(line string) bool { return strings.Contains(line, `"prime":true`) }) {
		t.Errorf("no machine was named prime:\n%s", strings.Join(at, "\n"))
	}
}
