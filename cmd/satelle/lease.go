package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const leaseUsage = "usage: satelle lease check [--json] (in a story worktree: its lease, the time elapsed, the lease time left and the round)"

type leaseMeter struct {
	Item         string `json:"item"`
	Epoch        uint64 `json:"epoch"`
	Holder       string `json:"holder"`
	Workflow     string `json:"workflow"`
	Station      string `json:"station"`
	Until        string `json:"until"`
	Live         bool   `json:"live"`
	Round        int    `json:"round"`
	Started      string `json:"started,omitempty"`
	Elapsed      int64  `json:"elapsed_seconds"`
	Left         int64  `json:"left_seconds"`
	LeaseSeconds int    `json:"lease_seconds"`
}

func leaseCommand(args []string, g globals) error {
	asJSON := false
	if len(args) == 0 || args[0] != "check" {
		return errors.New(leaseUsage)
	}
	for _, a := range args[1:] {
		if a != "--json" && a != "-json" {
			return errors.New(leaseUsage)
		}
		asJSON = true
	}
	x, err := findLease(g, "satelle lease check")
	if err != nil {
		return err
	}
	m := meterOf(x.state, x.item, x.lease.Epoch, x.lease.Holder, x.lease.Until, time.Now())
	if asJSON {
		return printJSON(m)
	}
	writeMeter(os.Stdout, m)
	return nil
}

func meterOf(s *factory.State, it *factory.Item, epoch uint64, holder string, until int64, now time.Time) leaseMeter {
	if l := it.Lease; l != nil && l.Epoch == epoch {
		holder, until = l.Owner, l.Until
	}
	m := leaseMeter{Item: it.ID, Epoch: epoch, Holder: holder, Workflow: it.Workflow, Station: it.Station,
		Until: time.UnixMilli(until).UTC().Format(time.RFC3339), Live: it.Lease != nil && it.Lease.Epoch == epoch && until > now.UnixMilli(),
		Round: s.SessionRound(it.ID, it.Station, epoch), LeaseSeconds: factory.LeaseSeconds}
	if m.Live {
		m.Left = (until - now.UnixMilli()) / 1000
	}
	if u := s.SessionUsage(it.ID, now); u != nil {
		for _, r := range u.Sessions {
			if r.Epoch == epoch {
				m.Started, m.Elapsed = r.Started, r.Seconds
			}
		}
	}
	return m
}

func writeMeter(w io.Writer, m leaseMeter) {
	state := "expired"
	if m.Live {
		state = "live"
	}
	fmt.Fprintf(w, "lease:   %s epoch %d held by %s until %s (%s)\n", m.Item, m.Epoch, m.Holder, m.Until, state)
	fmt.Fprintf(w, "station: %s (workflow %s), round %d\n", m.Station, m.Workflow, m.Round)
	if m.Started != "" {
		fmt.Fprintf(w, "elapsed: %s since the session launched at %s\n", seconds(m.Elapsed), m.Started)
	} else {
		fmt.Fprintf(w, "elapsed: unknown (no session launch is recorded for epoch %d)\n", m.Epoch)
	}
	if m.Live {
		fmt.Fprintf(w, "left:    %s of the %s lease, renewed while the session runs\n", seconds(m.Left), seconds(int64(m.LeaseSeconds)))
	} else {
		fmt.Fprintf(w, "left:    0s, the lease is not live\n")
	}
}

func seconds(n int64) string {
	return (time.Duration(n) * time.Second).String()
}
