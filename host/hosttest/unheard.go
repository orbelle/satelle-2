package hosttest

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/host/factory"
)

const NoGrace = "work_grace = \"0s\"\n"

func (s *Site) Silent(d time.Duration, hosts ...int) {
	s.T.Helper()
	if s.Memory != nil {
		s.Memory.Silent(d, hosts...)
		return
	}
	by := fmt.Sprintf("interval '%d milliseconds'", d.Milliseconds())
	change := "BEGIN; SELECT pg_advisory_xact_lock(id) FROM cloud.factories; "
	for _, id := range hosts {
		change += fmt.Sprintf("UPDATE cloud.hosts SET seen = seen - %s, serves = serves - %s WHERE host = %d; ", by, by, id)
		change += fmt.Sprintf("UPDATE cloud.leases SET until = until - %s WHERE host = %d; ", by, id)
	}
	cloudtest.Exec(s.T, s.Owner, change+"COMMIT")
}

func (m *Member) UnheardOf(id int64) (found factory.Unheard) {
	m.T.Helper()
	now, err := m.Status(m.T.Context())
	Must(m.T, err)
	if i := slices.IndexFunc(now.Unheard, func(u factory.Unheard) bool { return u.Machine == id }); i >= 0 {
		found = now.Unheard[i]
	}
	return found
}

func (m *Member) KeepsWorkOf(id int64, away time.Duration) {
	m.T.Helper()
	m.Until(fmt.Sprintf("status says that the work of machine %d is kept", id), func() bool {
		u := m.UnheardOf(id)
		return !u.Since.IsZero() && m.Role.Heard().Sub(u.Since) >= away
	})
}

func (s *Site) OnlyWorks(prime *Member, id int64, name string) {
	s.T.Helper()
	cloudtest.Exec(s.T, s.Owner, fmt.Sprintf("UPDATE cloud.credentials SET factory = 'trial', signed = '%s', machine = '%s' WHERE id = %d", cloud.ByDevice, name, id))
	prime.Until("the prime knows "+name, func() bool { return cloud.NameOf(prime.Role.Known(), id) == name })
}

func (m *Member) ListsMachine(id int64) bool {
	m.T.Helper()
	now, err := m.Status(m.T.Context())
	Must(m.T, err)
	return slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool { return h.ID == id })
}

func (s *Site) Removes(at *Member, id int64) {
	s.T.Helper()
	b := s.SignIn(at.Server, cloudtest.Ann)
	view := fmt.Sprintf("/f/trial/machines/machine-%d", id)
	if page := b.Submit(b.Open(at.Server+view+"?remove=1"), view+"/remove", nil); page.Status != http.StatusSeeOther {
		s.T.Fatalf("machine %d is not removed: %d\n%s", id, page.Status, page.Body)
	}
}
