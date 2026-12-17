package main

import (
	"fmt"
	"os"
	"os/user"
	"strconv"

	"github.com/orbelle/satelle/v2/internal/hostfs"
)

const notEnforced = "transitions attributable, not enforced: the ledger is writable by the agents' OS user"

type osAccount struct {
	UID  int
	Name string
}

func sessionsAccount() osAccount {
	a := osAccount{UID: os.Getuid(), Name: "uid " + strconv.Itoa(os.Getuid())}
	if u, err := user.Current(); err == nil && u.Username != "" {
		a.Name = u.Username
	}
	return a
}

func ledgerEnforcement(runtime, hubURL string, sessions osAccount) string {
	owner, known := hostfs.Owner(runtime)
	shared := !known || owner == sessions.UID
	switch {
	case hubURL == "" && shared:
		return fmt.Sprintf("ledger: %s (%s, the user sessions run as, owns %s)", notEnforced, sessions.Name, runtime)
	case hubURL == "":
		return fmt.Sprintf("ledger: transitions attributable, not enforced: a local file hub keeps the ledger in %s on this host; enforcement needs the hub elsewhere, reached only over /v1", runtime)
	case shared:
		return fmt.Sprintf("ledger: transitions attributable, not enforced: the hub at %s writes the ledger, but sessions run as %s, the OS user that holds this host's hub credentials; enforcement needs sessions run as a separate OS user", hubURL, sessions.Name)
	}
	return fmt.Sprintf("ledger: transitions enforced: the hub at %s writes the ledger over /v1 and sessions run as %s, a separate OS user", hubURL, sessions.Name)
}
