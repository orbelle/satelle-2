package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
)

const inviteUsage = "usage: satelle hub invite PRINCIPAL --person --roles R,..."

func inviteCommand(ctx context.Context, args []string, g globals) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New(inviteUsage)
	}
	if err := personAct("hub invite", ownerPerson); err != nil {
		return err
	}
	fs := flag.NewFlagSet("hub invite", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	person := fs.Bool("person", false, "invite a person")
	agent := fs.Bool("agent", false, "an agent principal (refused: approve a device for it)")
	roles := fs.String("roles", "", "comma-separated roles")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *person == *agent {
		return errors.New(inviteUsage)
	}
	req := hub.InviteRequest{Principal: args[0], Kind: "person"}
	if *agent {
		req.Kind = "agent"
	}
	for role := range strings.SplitSeq(*roles, ",") {
		if role = strings.TrimSpace(role); role != "" && !slices.Contains(req.Roles, role) {
			req.Roles = append(req.Roles, role)
		}
	}
	dir, err := runtimeDir(g)
	if err != nil {
		return err
	}
	c, url, err := replica.Client(dir)
	if err != nil {
		return refused(err)
	}
	inv, err := c.Invite(ctx, req)
	if err != nil {
		return refused(err)
	}
	fmt.Print(invitePrinted(url, req, inv))
	return nil
}

func invitePrinted(url string, req hub.InviteRequest, inv hub.Invitation) string {
	return fmt.Sprintf("principal %s: person with roles %s, recorded on the ledger\n"+
		"one-time invitation code (shown once, valid until %s):\n\n    %s\n\n"+
		"%s signs in with their own account and enters the code at %s,\n"+
		"or runs: satelle login %s --invite CODE\n",
		inv.Principal, strings.Join(req.Roles, ","), inv.Expires.UTC().Format(time.RFC3339), inv.Code,
		inv.Principal, inv.Page, hub.HubURL(url))
}

func membersCommand(ctx context.Context, args []string, g globals) error {
	if len(args) == 0 || args[0] == "ls" && len(args) != 1 || args[0] == "rm" && len(args) != 2 || args[0] != "ls" && args[0] != "rm" {
		return errors.New("usage: satelle hub members ls | satelle hub members rm PRINCIPAL")
	}
	if err := personAct("hub members", ownerPerson); err != nil {
		return err
	}
	dir, err := runtimeDir(g)
	if err != nil {
		return err
	}
	c, _, err := replica.Client(dir)
	if err != nil {
		return refused(err)
	}
	if args[0] == "rm" {
		m, err := c.RemoveMember(ctx, args[1])
		if err != nil {
			return refused(err)
		}
		fmt.Printf("removed %s's binding: its grants on this factory are revoked; the principal and its roles stay on the ledger\n", m.Principal)
		return nil
	}
	members, err := c.ListMembers(ctx)
	if err != nil {
		return refused(err)
	}
	printMembers(os.Stdout, members)
	return nil
}

func printMembers(w io.Writer, members []hub.Member) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PRINCIPAL\tBINDING\tSINCE")
	for _, m := range members {
		binding := "member"
		if m.Owner {
			binding = "owner"
		}
		since := m.Since.UTC().Format(time.RFC3339)
		if m.Admin {
			// A super admin of the server's settings: role owner on every
			// factory it serves, bound at its first sign-in.
			binding += ",admin"
			if m.Since.IsZero() {
				binding, since = "admin", "-"
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", m.Principal, binding, since)
	}
	tw.Flush()
}
