package auth

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

func TestInvitationContract(t *testing.T) {
	cases := []struct {
		name string
		test contract
	}{
		{"AC1 invite stores a digest", contractInviteAC1},
		{"AC2 redeem binds and spends", contractRedeemAC2},
		{"AC3 spent expired unknown", contractRedeemInvalidAC3},
		{"AC4 conflicts leave the invitation unspent", contractRedeemConflictAC4},
		{"AC4 concurrent redemption binds once", contractRedeemConcurrentAC4},
		{"AC6 remove member revokes grants", contractRemoveMemberAC6},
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

func invite(t *testing.T, s *Store, principal string) string {
	t.Helper()
	code, _, err := s.Invite(principal, "bob")
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func contractInviteAC1(t *testing.T, s *Store, c *clock) {
	code, inv, err := s.Invite("ada", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(code, InvitePrefix) || len(code) != len(InvitePrefix)+64 {
		t.Errorf("AC1: code %q is not 32 random bytes", code)
	}
	if inv.Principal != "ada" || inv.InvitedBy != "bob" || !inv.Created.Equal(c.t) || !inv.Expires.Equal(c.t.Add(7*24*time.Hour)) {
		t.Errorf("AC1: invitation %+v", inv)
	}
	other, _, _ := s.Invite("ada", "bob")
	if other == code {
		t.Error("AC1: two invitations share a code")
	}
	for _, bad := range []string{"", "../x", "agent:x y"} {
		if _, _, err := s.Invite(bad, "bob"); err == nil {
			t.Errorf("AC1: invitation for %q accepted", bad)
		}
	}
}

func contractRedeemAC2(t *testing.T, s *Store, c *clock) {
	code := invite(t, s, "ada")
	acct := AccountKey("n", "ada")
	tok, err := s.IssueGrant(acct, KindPerson, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(tok.AccessToken); !errors.Is(err, hub.ErrNotMember) {
		t.Fatalf("AC2: before redemption: %v", err)
	}
	if got, _, err := s.PersonAccount(tok.AccessToken); err != nil || got != acct {
		t.Fatalf("AC2: person account: %q %v", got, err)
	}
	b, err := s.RedeemInvitation(code, acct)
	if err != nil || b.Principal != "ada" || b.Account != acct || b.Owner || !b.Created.Equal(c.t) {
		t.Fatalf("AC2: redeem: %+v %v", b, err)
	}
	if p, err := s.Authenticate(tok.AccessToken); err != nil || p != "ada" {
		t.Fatalf("AC2: after redemption: %q %v", p, err)
	}
	if _, err := s.RedeemInvitation(code, AccountKey("n", "other")); !errors.Is(err, ErrInvitationInvalid) {
		t.Errorf("AC2: the invitation was not spent: %v", err)
	}
	dev, _ := s.IssueDeviceToken(acct, "ada", "box", time.Hour)
	if _, _, err := s.PersonAccount(dev); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Errorf("AC2: a device grant redeems: %v", err)
	}
}

func contractRedeemInvalidAC3(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("n", "ada")
	for name, code := range map[string]string{
		"empty":        "",
		"wrong prefix": AccessPrefix + strings.Repeat("0", 64),
		"unknown":      InvitePrefix + strings.Repeat("0", 64),
	} {
		if _, err := s.RedeemInvitation(code, acct); !errors.Is(err, ErrInvitationInvalid) {
			t.Errorf("AC3: %s: %v", name, err)
		}
	}
	code := invite(t, s, "ada")
	c.t = c.t.Add(InvitationTTL)
	if _, err := s.RedeemInvitation(code, acct); !errors.Is(err, ErrInvitationInvalid) {
		t.Errorf("AC3: expired: %v", err)
	}
	if all, _ := s.Bindings(); len(all) != 0 {
		t.Errorf("AC3: bound %+v", all)
	}
}

func contractRedeemConflictAC4(t *testing.T, s *Store, _ *clock) {
	bob, ada, eve := AccountKey("n", "bob"), AccountKey("n", "ada"), AccountKey("n", "eve")
	if ok, err := s.BindOwner(bob, "bob"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	code := invite(t, s, "ada")
	if _, err := s.RedeemInvitation(code, bob); !errors.Is(err, ErrAccountBound) {
		t.Errorf("AC4: an account bound to another principal: %v", err)
	}
	if _, err := s.RedeemInvitation(code, ada); err != nil {
		t.Fatalf("AC4: the refused invitation was spent: %v", err)
	}
	again := invite(t, s, "ada")
	if _, err := s.RedeemInvitation(again, eve); !errors.Is(err, ErrPrincipalBound) {
		t.Errorf("AC4: a principal bound to another account: %v", err)
	}
	if _, err := s.RedeemInvitation(again, ada); !errors.Is(err, ErrPrincipalBound) && !errors.Is(err, ErrAccountBound) {
		t.Errorf("AC4: the same account again: %v", err)
	}
	if _, err := s.RemoveMember("ada"); err != nil {
		t.Fatal(err)
	}
	if b, err := s.RedeemInvitation(again, eve); err != nil || b.Principal != "ada" {
		t.Errorf("AC4: the refused invitation was spent: %+v %v", b, err)
	}
}

func contractRedeemConcurrentAC4(t *testing.T, s *Store, _ *clock) {
	code := invite(t, s, "ada")
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.RedeemInvitation(code, AccountKey("n", strings.Repeat("x", i+1)))
			if err == nil {
				mu.Lock()
				won++
				mu.Unlock()
			} else if !errors.Is(err, ErrInvitationInvalid) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if all, _ := s.Bindings(); won != 1 || len(all) != 1 {
		t.Fatalf("AC4: concurrent redemptions bound %d: %+v", won, all)
	}
}

func contractRemoveMemberAC6(t *testing.T, s *Store, _ *clock) {
	bob, ada := AccountKey("n", "bob"), AccountKey("n", "ada")
	if ok, err := s.BindOwner(bob, "bob"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := s.RedeemInvitation(invite(t, s, "ada"), ada); err != nil {
		t.Fatal(err)
	}
	pair, _ := s.IssueGrant(ada, KindPerson, "laptop")
	dev, _ := s.IssueDeviceToken(ada, "ada", "box", time.Hour)
	agent, _ := s.IssueDeviceToken(bob, "worker", "nuc", time.Hour)
	keep, _ := s.IssueGrant(bob, KindPerson, "desk")
	sess, _ := s.StartSession(ada)
	members := Members{Store: s, Page: "https://hub.example/invite"}
	list, err := members.ListMembers()
	if err != nil || len(list) != 2 || list[0].Principal != "ada" || list[0].Owner || list[1].Principal != "bob" || !list[1].Owner {
		t.Fatalf("AC6: members %+v %v", list, err)
	}
	if _, err := members.RemoveMember("bob"); !errors.Is(err, hub.ErrOwnerBinding) {
		t.Errorf("AC6: the owner's binding removed: %v", err)
	}
	if _, err := members.RemoveMember("nobody"); !errors.Is(err, hub.ErrNoMember) {
		t.Errorf("AC6: unknown member: %v", err)
	}
	m, err := members.RemoveMember("ada")
	if err != nil || m.Principal != "ada" {
		t.Fatalf("AC6: remove: %+v %v", m, err)
	}
	for name, tok := range map[string]string{"sign-in": pair.AccessToken, "device": dev} {
		if _, err := s.Authenticate(tok); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("AC6: ada's %s grant still authenticates: %v", name, err)
		}
	}
	if _, err := s.Refresh(pair.RefreshToken); !errors.Is(err, ErrUnknownRefresh) {
		t.Errorf("AC6: ada's refresh token: %v", err)
	}
	if _, err := s.Session(sess); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Errorf("AC6: ada's browser session: %v", err)
	}
	for name, tok := range map[string]string{"owner sign-in": keep.AccessToken, "agent device": agent} {
		if _, err := s.Authenticate(tok); err != nil {
			t.Errorf("AC6: %s revoked with ada: %v", name, err)
		}
	}
	if list, _ := members.ListMembers(); len(list) != 1 || list[0].Principal != "bob" {
		t.Errorf("AC6: members after rm %+v", list)
	}
	if _, err := members.RemoveMember("ada"); !errors.Is(err, hub.ErrNoMember) {
		t.Errorf("AC6: removed twice: %v", err)
	}
}
