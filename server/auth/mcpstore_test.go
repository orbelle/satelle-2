package auth

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

func TestMCPStoreContract(t *testing.T) {
	cases := []struct {
		name string
		test contract
	}{
		{"AC2 client registrations lapse and are capped", contractMCPClients},
		{"AC7 mcp grants", contractMCPGrants},
		{"AC8 factory removal and revoked records", contractMCPRevocation},
		{"AC7 mcp codes", contractMCPCodes},
	}
	for _, st := range stores {
		t.Run(st.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					s := st.open(t)
					c := &clock{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
					s.Now = c.now
					tc.test(t, s, c)
				})
			}
		})
	}
}

func contractMCPClients(t *testing.T, s *Store, c *clock) {
	reg, err := s.RegisterClient(MCPClient{Name: "Claude", RedirectURIs: []string{"https://claude.ai/cb"}, GrantTypes: []string{"authorization_code", "refresh_token"}, Source: "192.0.2.1"})
	if err != nil || !strings.HasPrefix(reg.ID, ClientPrefix) || len(reg.ID) != len(ClientPrefix)+32 {
		t.Fatalf("AC2: register: %+v %v", reg, err)
	}
	got, err := s.Client(reg.ID)
	if err != nil || got.Name != "Claude" || !slices.Equal(got.RedirectURIs, reg.RedirectURIs) || !slices.Equal(got.GrantTypes, reg.GrantTypes) {
		t.Fatalf("AC2: look up: %+v %v", got, err)
	}
	for _, bad := range []string{"", "sdmc_", ClientPrefix + strings.Repeat("0", 32), "https://x/y"} {
		if _, err := s.Client(bad); !errors.Is(err, ErrUnknownClient) {
			t.Errorf("AC2: client %q: %v", bad, err)
		}
	}
	c.t = c.t.Add(ClientIdle - time.Hour)
	if err := s.TouchClient(reg.ID); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(ClientIdle - time.Hour)
	if _, err := s.Client(reg.ID); err != nil {
		t.Errorf("AC2: a use did not renew the registration: %v", err)
	}
	c.t = c.t.Add(2 * time.Hour)
	if _, err := s.Client(reg.ID); !errors.Is(err, ErrUnknownClient) {
		t.Errorf("AC2: a registration unused for 30 days: %v", err)
	}
	now := c.t
	for i := range 3 {
		ok, err := s.b.registerClient(MCPClient{ID: ClientPrefix + strings.Repeat(string(rune('a'+i)), 32), RedirectURIs: []string{"https://x/cb"}, GrantTypes: []string{"authorization_code"}, Created: now, LastUsed: now}, 3, now.Add(-ClientIdle))
		if err != nil || !ok {
			t.Fatalf("AC2: registration %d under the cap: %v %v", i, ok, err)
		}
	}
	ok, err := s.b.registerClient(MCPClient{ID: ClientPrefix + strings.Repeat("f", 32), RedirectURIs: []string{"https://x/cb"}, GrantTypes: []string{"authorization_code"}, Created: now, LastUsed: now}, 3, now.Add(-ClientIdle))
	if err != nil || ok {
		t.Errorf("AC2: a registration past the cap was stored: %v %v", ok, err)
	}
	ok, err = s.b.registerClient(MCPClient{ID: ClientPrefix + strings.Repeat("e", 32), RedirectURIs: []string{"https://x/cb"}, GrantTypes: []string{"authorization_code"}, Created: now, LastUsed: now}, 3, now.Add(time.Second))
	if err != nil || !ok {
		t.Errorf("AC2: lapsed registrations still count against the cap: %v %v", ok, err)
	}
}

func contractMCPGrants(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("n", "carol")
	if _, err := s.IssueMCPGrant(acct, "sdmc_x", "Claude", []string{"lab"}, "satelle.read"); !errors.Is(err, hub.ErrNotMember) {
		t.Errorf("AC9: an MCP grant for an unbound account: %v", err)
	}
	if ok, err := s.BindOwner(acct, "carol"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := s.IssueMCPGrant(acct, "sdmc_x", "Claude", nil, "satelle.read"); !errors.Is(err, ErrNoFactory) {
		t.Errorf("AC7: an MCP grant naming no factory: %v", err)
	}
	pair, err := s.IssueMCPGrant(acct, "sdmc_x", "Claude", []string{"lab", "other"}, "satelle.read")
	if err != nil {
		t.Fatal(err)
	}
	g, principal, err := s.MCPAccess(pair.AccessToken)
	if err != nil || principal != "carol" || g.Kind != KindMCP || g.ClientID != "sdmc_x" || g.ClientName != "Claude" || !slices.Equal(g.Factories, []string{"lab", "other"}) || g.Scope != "satelle.read" {
		t.Fatalf("AC7: %+v %q %v", g, principal, err)
	}
	if _, _, _, err := s.AuthenticateKind(pair.AccessToken); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Errorf("AC7: an MCP token authenticated at /v1: %v", err)
	}
	cli, err := s.IssueGrant(acct, KindPerson, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.MCPAccess(cli.AccessToken); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Errorf("AC7: a CLI token was taken as an MCP token: %v", err)
	}
	refuse := errors.New("refused")
	if _, err := s.RefreshFor(pair.RefreshToken, func(GrantRecord) error { return refuse }); !errors.Is(err, refuse) {
		t.Fatalf("AC7: %v", err)
	}
	c.t = c.t.Add(time.Hour)
	next, err := s.RefreshFor(pair.RefreshToken, func(g GrantRecord) error {
		if g.Kind != KindMCP {
			return refuse
		}
		return nil
	})
	if err != nil {
		t.Fatalf("AC7: a refused check burnt the refresh token: %v", err)
	}
	if next.Grant.ID != g.ID || !slices.Equal(next.Grant.Factories, g.Factories) || next.Grant.Scope != g.Scope || next.Grant.ClientID != g.ClientID {
		t.Errorf("AC7: refresh changed the grant: %+v", next.Grant)
	}
	if _, err := s.Refresh(pair.RefreshToken); !errors.Is(err, ErrRefreshReused) {
		t.Errorf("AC7: rotated token: %v", err)
	}
}

func contractMCPRevocation(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("n", "carol")
	if ok, err := s.BindOwner(acct, "carol"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	pair, err := s.IssueMCPGrant(acct, "sdmc_x", "Claude", []string{"lab", "other"}, "satelle.read satelle.write")
	if err != nil {
		t.Fatal(err)
	}
	f := FactoryGrants{Store: s, Factory: func() (string, error) { return "lab", nil }}
	listed, err := f.ListGrants()
	if err != nil || len(listed) != 1 || listed[0].ClientName != "Claude" || !slices.Equal(listed[0].Factories, []string{"lab", "other"}) || listed[0].Scope != "satelle.read satelle.write" {
		t.Fatalf("AC8: %+v %v", listed, err)
	}
	left, err := f.ReleaseGrant(pair.Grant.ID)
	if err != nil || !slices.Equal(left, []string{"other"}) {
		t.Fatalf("AC8: release: %v %v", left, err)
	}
	if g, _, err := s.MCPAccess(pair.AccessToken); err != nil || !slices.Equal(g.Factories, []string{"other"}) {
		t.Errorf("AC8: after release: %+v %v", g, err)
	}
	if listed, _ := f.ListGrants(); len(listed) != 0 {
		t.Errorf("AC8: a grant no longer naming lab is listed for it: %+v", listed)
	}
	if revoked, _ := s.RevokedGrants(); len(revoked) != 0 {
		t.Errorf("AC8: a release was recorded as a revocation: %+v", revoked)
	}
	g := FactoryGrants{Store: s, Factory: func() (string, error) { return "other", nil }}
	c.t = c.t.Add(time.Hour)
	if left, err := g.ReleaseGrant(pair.Grant.ID); err != nil || left != nil {
		t.Fatalf("AC8: releasing the last factory: %v %v", left, err)
	}
	if _, _, err := s.MCPAccess(pair.AccessToken); err == nil {
		t.Error("AC8: a grant with no factory left is live")
	}
	whole, err := s.IssueMCPGrant(acct, "sdmc_y", "Grok", []string{"lab", "other"}, "satelle.read")
	if err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Hour)
	if err := f.RevokeGrant(whole.Grant.ID); err != nil {
		t.Fatal(err)
	}
	revoked, err := s.RevokedGrants()
	if err != nil || len(revoked) != 2 {
		t.Fatalf("AC8: revoked records %+v %v", revoked, err)
	}
	r := revoked[1]
	if r.ID != whole.Grant.ID || r.Account != acct || r.ClientID != "sdmc_y" || r.ClientName != "Grok" || !slices.Equal(r.Factories, []string{"lab", "other"}) ||
		r.Scope != "satelle.read" || !r.Created.Equal(whole.Grant.Created) || !r.Revoked.Equal(c.t) {
		t.Errorf("AC8: revoked record %+v", r)
	}
	if revoked[0].ID != pair.Grant.ID || !slices.Equal(revoked[0].Factories, []string{"other"}) {
		t.Errorf("AC8: %+v", revoked[0])
	}
	if _, err := f.ReleaseGrant(whole.Grant.ID); !errors.Is(err, hub.ErrNoGrant) {
		t.Errorf("AC8: releasing a revoked grant: %v", err)
	}
}

func contractMCPCodes(t *testing.T, s *Store, _ *clock) {
	acct := AccountKey("n", "carol")
	code, err := s.IssueCode(Code{Account: acct, ClientID: "sdmc_x", RedirectURI: "http://127.0.0.1:1/cb", Resource: "https://h/mcp",
		Challenge: strings.Repeat("a", 43), ClientName: "Claude", Factories: []string{"lab"}, Scope: "satelle.read"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.RedeemCode(code)
	if err != nil || got.ClientName != "Claude" || !slices.Equal(got.Factories, []string{"lab"}) || got.Scope != "satelle.read" || got.Resource != "https://h/mcp" {
		t.Errorf("AC7: %+v %v", got, err)
	}
}
