package main

import "testing"

func TestATitleStandsApartFromTheItemsThatATaskCarries(t *testing.T) {
	t.Parallel()
	for want, r := range map[string]row{
		"sto_1 sto_2":               {Carries: []string{"sto_1", "sto_2"}},
		"Release 1.4 (sto_1 sto_2)": {Title: "Release 1.4", Carries: []string{"sto_1", "sto_2"}},
		"Part one":                  {Title: "Part one"},
	} {
		if got := r.name(); got != want {
			t.Errorf("the list says %q and not %q", got, want)
		}
	}
}
