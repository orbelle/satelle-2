package main

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

func TestInvitePrintedAC1(t *testing.T) {
	code := "sdiv_" + strings.Repeat("ab", 32)
	expires := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	out := invitePrinted("https://hub.example/", hub.InviteRequest{Principal: "ada", Kind: "person", Roles: []string{"operator", "intake"}},
		hub.Invitation{Principal: "ada", Code: code, Page: "https://hub.example/invite", Expires: expires})
	for _, want := range []string{"principal ada: person with roles operator,intake", "\n    " + code + "\n", "2026-12-24T08:00:00Z",
		"enters the code at https://hub.example/invite", "satelle login https://hub.example --invite CODE"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC1: missing %q in\n%s", want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		for _, word := range strings.Fields(line) {
			if strings.Contains(word, "://") && strings.Contains(word, code) {
				t.Errorf("AC1: the code is part of a URL: %q", word)
			}
		}
	}
}

func TestPrintMembersAC6(t *testing.T) {
	var b strings.Builder
	since := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	printMembers(&b, []hub.Member{{Principal: "ada", Since: since}, {Principal: "bob", Owner: true, Since: since}})
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 || strings.Fields(lines[0])[0] != "PRINCIPAL" ||
		strings.Join(strings.Fields(lines[1]), " ") != "ada member - 2026-12-17T09:00:00Z" ||
		strings.Join(strings.Fields(lines[2]), " ") != "bob owner - 2026-12-17T09:00:00Z" {
		t.Errorf("AC6: members table:\n%s", b.String())
	}
}

func TestAC5HubMembersShowsTheSuperAdmins(t *testing.T) {
	var b strings.Builder
	since := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	printMembers(&b, []hub.Member{{Principal: "bob", Owner: true, SuperAdmin: true, Since: since}, {Principal: "dana", SuperAdmin: true}})
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "SUPER ADMIN") ||
		strings.Join(strings.Fields(lines[1]), " ") != "bob owner yes 2026-12-17T09:00:00Z" ||
		strings.Join(strings.Fields(lines[2]), " ") != "dana unbound yes -" {
		t.Errorf("AC5: members table:\n%s", b.String())
	}
}
