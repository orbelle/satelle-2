package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

type Invitation struct {
	Principal string    `json:"principal"`
	Code      string    `json:"code"`
	Page      string    `json:"page"`
	Expires   time.Time `json:"expires"`
}

type Member struct {
	Principal string `json:"principal"`
	Owner     bool   `json:"owner,omitempty"`
	// SuperAdmin is a super admin of the server's settings: role owner on
	// the factories the server serves that record its grant, whether or not
	// it has signed in yet.
	SuperAdmin bool      `json:"super_admin,omitempty"`
	Since      time.Time `json:"since,omitzero"`
}

type Members interface {
	Invite(principal, invitedBy string) (Invitation, error)
	ListMembers() ([]Member, error)
	RemoveMember(principal string) (Member, error)
}

type InviteRequest struct {
	Principal string   `json:"principal"`
	Kind      string   `json:"kind"`
	Roles     []string `json:"roles"`
}

var (
	ErrNoMember        = errors.New("no account is bound to that principal")
	ErrOwnerBinding    = errors.New("the bound owner's binding is not removed by hub members rm")
	ErrMembersOwner    = errors.New("only a person with role owner invites people and administers members")
	ErrInviteAgent     = errors.New("an agent principal is never bound to a sign-in: an owner approves a device for it instead (satelle login URL --device --as PRINCIPAL, approved at <base>/device)")
	ErrInviteKind      = errors.New("an invitation names kind person")
	ErrNoMembersAtHost = errors.New("this hub takes no invitations and has no sign-in members")
)

func (h Server) serveMembers(r *http.Request, f *factory.Factory, s *factory.State, actor, credential string, rep *Reply) (int, string) {
	if h.Members == nil {
		return 404, ErrNoMembersAtHost.Error()
	}
	if !s.Authority[actor].Person || !slices.Contains([]string{KindPerson, KindDevice, CredentialTokenFile}, credential) ||
		kernel.Require(s.Authority, actor, "owner") != nil {
		return 403, ErrMembersOwner.Error()
	}
	switch {
	case r.URL.Path == "/v1/invitations":
		if r.Method != "POST" {
			return 405, "method not allowed"
		}
		var req InviteRequest
		dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return 400, "malformed invitation request"
		}
		switch req.Kind {
		case "agent":
			return 400, ErrInviteAgent.Error()
		case "person":
		default:
			return 400, ErrInviteKind.Error()
		}
		if err := f.AddPrincipal(actor, req.Principal, kernel.Principal{Person: true, Roles: req.Roles}); err != nil {
			return 409, err.Error()
		}
		inv, err := h.Members.Invite(req.Principal, actor)
		if err != nil {
			return 503, "the principal is on the ledger, but the invitation could not be stored; invite again"
		}
		rep.Invitation = &inv
		return 200, ""
	case r.URL.Path == "/v1/members":
		if r.Method != "GET" {
			return 405, "method not allowed"
		}
		all, err := h.Members.ListMembers()
		if err != nil {
			return 503, "cannot read members"
		}
		rep.Members = append([]Member{}, all...)
		return 200, ""
	}
	if r.Method != "DELETE" {
		return 405, "method not allowed"
	}
	m, err := h.Members.RemoveMember(strings.TrimPrefix(r.URL.Path, "/v1/members/"))
	switch {
	case errors.Is(err, ErrNoMember):
		return 404, ErrNoMember.Error()
	case errors.Is(err, ErrOwnerBinding):
		return 409, ErrOwnerBinding.Error()
	case err != nil:
		return 503, "cannot remove the member"
	}
	rep.Members = []Member{m}
	return 200, ""
}

func (c *Client) Invite(ctx context.Context, req InviteRequest) (Invitation, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return Invitation{}, err
	}
	rep, err := c.call(ctx, "POST", "/v1/invitations", bytes.NewReader(b), nil)
	if err != nil {
		return Invitation{}, err
	}
	if rep.Invitation == nil || rep.Invitation.Code == "" {
		return Invitation{}, errors.New("the hub returned no invitation")
	}
	return *rep.Invitation, nil
}

func (c *Client) ListMembers(ctx context.Context) ([]Member, error) {
	rep, err := c.call(ctx, "GET", "/v1/members", nil, nil)
	return rep.Members, err
}

func (c *Client) RemoveMember(ctx context.Context, principal string) (Member, error) {
	rep, err := c.call(ctx, "DELETE", "/v1/members/"+url.PathEscape(principal), nil, nil)
	if err != nil {
		return Member{}, err
	}
	if len(rep.Members) != 1 {
		return Member{}, errors.New("the hub did not confirm the removal")
	}
	return rep.Members[0], nil
}
