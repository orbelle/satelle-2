package auth

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

type Invitation struct {
	Principal string    `json:"principal"`
	InvitedBy string    `json:"invited_by"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
	Accepted  time.Time `json:"accepted,omitzero"`
	Account   string    `json:"account,omitempty"`
}

const (
	InvitePrefix  = "sdiv_"
	InvitationTTL = 7 * 24 * time.Hour
)

var (
	ErrInvitationInvalid = errors.New("the invitation is not valid: it is spent, expired or unknown")
	ErrAccountBound      = errors.New("this account is already bound to another principal of the factory")
	ErrPrincipalBound    = errors.New("the invited principal is already bound to an account")
)

func (s *Store) Invite(principal, invitedBy string) (string, Invitation, error) {
	if !principalName.MatchString(principal) {
		return "", Invitation{}, fmt.Errorf("%q is not a principal name", principal)
	}
	code, err := newSecret(InvitePrefix)
	if err != nil {
		return "", Invitation{}, err
	}
	now := s.now().UTC()
	inv := Invitation{Principal: principal, InvitedBy: invitedBy, Created: now, Expires: now.Add(InvitationTTL)}
	if err := s.b.putInvitation(digest(code), inv); err != nil {
		return "", Invitation{}, err
	}
	return code, inv, nil
}

func (s *Store) RedeemInvitation(code, account string) (Binding, error) {
	if !validSecret(code, InvitePrefix) {
		return Binding{}, ErrInvitationInvalid
	}
	if !validKey(account) {
		return Binding{}, errors.New("redemption needs an account")
	}
	return s.b.redeemInvitation(digest(code), account, s.now().UTC())
}

func (s *Store) PersonAccount(bearer string) (string, error) {
	g, err := s.AccessGrant(bearer)
	if err != nil {
		return "", err
	}
	if g.Kind != KindPerson {
		return "", hub.ErrUnauthenticated
	}
	if err := s.live(g); err != nil {
		return "", err
	}
	return g.Account, nil
}

func (s *Store) RemoveMember(principal string) (Binding, error) {
	all, err := s.Bindings()
	if err != nil {
		return Binding{}, err
	}
	var b Binding
	found := false
	for _, o := range all {
		if o.Principal == principal {
			b, found = o, true
		}
	}
	if !found {
		return Binding{}, hub.ErrNoMember
	}
	if b.Owner {
		return Binding{}, hub.ErrOwnerBinding
	}
	removed, ok, err := s.b.unbind(principal)
	if err != nil {
		return Binding{}, err
	}
	if !ok {
		return Binding{}, hub.ErrNoMember
	}
	return removed, s.revokeMember(removed)
}

func (s *Store) revokeMember(b Binding) error {
	grants, err := s.b.signIns()
	if err != nil {
		return err
	}
	var errs []error
	for _, g := range grants {
		if g.actsAsBinding() && g.Account == b.Account || g.Kind == KindDevice && g.Principal == b.Principal {
			if _, err := s.revoke(g.ID); err != nil {
				errs = append(errs, err)
			}
		}
	}
	sessions, err := s.b.grants(bucketSessions)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, t := range sessions {
		if t.Account == b.Account {
			if _, err := s.b.deleteGrant(bucketSessions, t.ID); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

type Members struct {
	Store       *Store
	Page        string
	SuperAdmins []SuperAdmin
}

func (m Members) Invite(principal, invitedBy string) (hub.Invitation, error) {
	code, inv, err := m.Store.Invite(principal, invitedBy)
	if err != nil {
		return hub.Invitation{}, err
	}
	return hub.Invitation{Principal: inv.Principal, Code: code, Page: m.Page, Expires: inv.Expires}, nil
}

func (m Members) ListMembers() ([]hub.Member, error) {
	all, err := m.Store.Bindings()
	if err != nil {
		return nil, err
	}
	admins := SuperAdminPrincipals(m.SuperAdmins)
	out := make([]hub.Member, 0, len(all)+len(admins))
	for _, b := range all {
		out = append(out, hub.Member{Principal: b.Principal, Owner: b.Owner, SuperAdmin: slices.Contains(admins, b.Principal), Since: b.Created})
	}
	for _, p := range admins {
		if !slices.ContainsFunc(out, func(o hub.Member) bool { return o.Principal == p }) {
			out = append(out, hub.Member{Principal: p, SuperAdmin: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Principal < out[j].Principal })
	return out, nil
}

func (m Members) RemoveMember(principal string) (hub.Member, error) {
	b, err := m.Store.RemoveMember(principal)
	if err != nil {
		return hub.Member{}, err
	}
	return hub.Member{Principal: b.Principal, Owner: b.Owner, Since: b.Created}, nil
}

var _ hub.Members = Members{}
