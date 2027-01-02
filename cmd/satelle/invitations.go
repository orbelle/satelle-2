package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host"
)

func (c call) invitations(here string, ask cloud.AskInvitations) (told cloud.InvitationsTold, err error) {
	root, err := host.Find(here)
	if err != nil {
		return told, err
	}
	if ask.Do != "" {
		if err := host.MachineMayAct(root, "invitation "+ask.Do); err != nil {
			return told, err
		}
	}
	return host.Invitations(c.ctx, root, ask)
}

func (c call) invitationNew(here string) error {
	role, args, err := option(c.args, "--role")
	if err != nil {
		return err
	}
	sure := slices.Contains(args, "--sure")
	args = slices.DeleteFunc(args, func(a string) bool { return a == "--sure" })
	if role == "" || len(args) != 2 {
		return errUsage
	}
	address, name := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
	made, err := c.invitations(here, cloud.AskInvitations{Do: cloud.InvitationInvite, Address: address, Name: name, Role: role, Sure: sure})
	if err != nil {
		if said := err.Error(); strings.Contains(said, cloud.SendSure) {
			return errors.New(strings.ReplaceAll(said, cloud.SendSure, "Add --sure"))
		}
		return err
	}
	c.say("%s is invited as %s with this link: %s", plain(name), plain(role), plain(made.Link))
	all, err := c.invitations(here, cloud.AskInvitations{})
	if err != nil {
		return fmt.Errorf("the invitation is made, and whether it is mailed is not known: %w", err)
	}
	i := slices.IndexFunc(all.Invitations, func(i cloud.InvitationTold) bool { return i.Name == name })
	switch {
	case i < 0:
		return errors.New("the invitation was made, and is not open any more")
	case all.Invitations[i].Mail == cloud.NotMailed:
		c.say("it is not mailed: give the link to the person yourself")
	default:
		c.say("it is mailed to %s, and its mail stands at: %s", plain(address), mailOf(all.Invitations[i]))
	}
	return nil
}

func mailOf(i cloud.InvitationTold) string {
	if i.Why == "" {
		return plain(i.Mail)
	}
	return plain(i.Mail + ": " + i.Why)
}

func (c call) invitationList(here string) error {
	if len(c.args) != 0 {
		return errUsage
	}
	told, err := c.invitations(here, cloud.AskInvitations{})
	if err != nil {
		return err
	}
	if c.json {
		return c.encode(told.Invitations)
	}
	var rows [][]string
	for _, i := range told.Invitations {
		rows = append(rows, []string{strconv.FormatInt(i.ID, 10), plain(i.Address), plain(i.Name), plain(i.Role), "by " + plain(i.By), "until " + i.Expires.UTC().Format(time.RFC3339), mailOf(i)})
	}
	c.table(rows)
	return nil
}

func (c call) ofInvitation(here, do string) (cloud.InvitationsTold, error) {
	if len(c.args) != 1 {
		return cloud.InvitationsTold{}, errUsage
	}
	id, err := strconv.ParseInt(c.args[0], 10, 64)
	if err != nil {
		return cloud.InvitationsTold{}, fmt.Errorf("%q is not the ID of an invitation: satelle invitation ls lists them", c.args[0])
	}
	return c.invitations(here, cloud.AskInvitations{Do: do, Invitation: id})
}

func (c call) invitationAgain(here string) error {
	told, err := c.ofInvitation(here, cloud.InvitationAgain)
	if err != nil {
		return err
	}
	c.say("the invitation is sent again with this link, and the one before is no longer good: %s", plain(told.Link))
	c.say("it has a new ID, which satelle invitation ls lists")
	return nil
}

func (c call) invitationWithdraw(here string) error {
	if _, err := c.ofInvitation(here, cloud.InvitationWithdraw); err != nil {
		return err
	}
	c.say("the invitation %s is withdrawn, and its link is no longer good", c.args[0])
	return nil
}
