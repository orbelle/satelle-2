package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	InvitationLife = 7 * 24 * time.Hour

	untoldMaker = "''"
	calledMaker = "(SELECT principal FROM cloud.accounts WHERE id = f.account)"
	openInvite  = "i.used IS NULL AND i.ended IS NULL AND i.expires > clock_timestamp()"

	emptiedInvite = "address = '', secret = NULL, mail = NULL"
)

const (
	onceAMinute = " ON CONFLICT (factory, account) DO UPDATE SET at = excluded.at WHERE v.at < excluded.at - interval '1 minute'"
	visited     = "INSERT INTO cloud.visits AS v (factory, account, at) VALUES ($1, $2, clock_timestamp())" + onceAMinute
	visiting    = `WITH visit AS (INSERT INTO cloud.visits AS v (factory, account, at) SELECT f.id, s.account, clock_timestamp() FROM cloud.sessions s CROSS JOIN LATERAL (SELECT f.id FROM cloud.factories f
		LEFT JOIN cloud.members m ON m.factory = f.id AND m.account = s.account WHERE f.name = $3 AND (m.account IS NULL AND f.account = s.account OR m.account IS NOT NULL AND m.ended IS NULL)
		ORDER BY f.account <> s.account, f.id LIMIT 1) f WHERE s.hash = $1 AND s.expires > now()` + onceAMinute + ") "
)

const opens = "(-f.id = $1 OR f.account = $1 AND NOT EXISTS (SELECT FROM cloud.members m WHERE m.factory = f.id AND m.account = $1) OR EXISTS (SELECT FROM cloud.members m WHERE m.factory = f.id AND m.account = $1 AND m.ended IS NULL))"

type Access struct {
	Factory string
	Maker   int64
	Name    string
	Role    string
	Rights  []string
	Members []staff.Member
	Out     map[string]bool
	Cleared []uint64
	Stand   Stand

	id    int64
	makes bool
	crew  staff.Staff
}

type Stand struct {
	Event    uint64
	Versions int64
	Machines string
	Seen     string
}

var standing = "'Stand', (" + fmt.Sprintf(`SELECT json_build_object(
	'Event', coalesce((SELECT sequence FROM cloud.events WHERE factory = f.id ORDER BY sequence DESC LIMIT 1), 0),
	'Versions', coalesce((SELECT sum(version)::bigint FROM cloud.live_sections WHERE factory = f.id AND section = ANY('{%[1]s}'::text[])), 0),
	'Machines', coalesce(md5(string_agg(concat_ws(' ', h.host, h.serves > clock_timestamp(), h.seen < clock_timestamp() - interval '%[2]d seconds', h.seen < clock_timestamp() - interval '%[3]d seconds' AND %[4]s,
			coalesce(p.until > clock_timestamp(), false)), ',' ORDER BY h.host)
		|| coalesce((array_agg(h.host ORDER BY coalesce(p.until > clock_timestamp(), false) DESC, h.seen DESC, h.host) FILTER (WHERE jsonb_typeof(h.agents) = 'array'))[1]::text, '')), ''),
	'Seen', coalesce(md5(string_agg(concat_ws(' ', h.host, extract(epoch FROM h.seen)), ',' ORDER BY h.host)), ''))
	FROM cloud.hosts h JOIN cloud.credentials c ON c.id = h.host LEFT JOIN cloud.primes p ON p.factory = h.factory AND p.host = h.host
	WHERE h.factory = f.id AND h.removed IS NULL`, strings.Join(sections, ","), int(Lease.Seconds()), int(forgotten.Seconds()), forWork) + ")"

func (a Access) May(right string) bool { return slices.Contains(a.Rights, right) }

type row struct {
	Account int64
	Name    string
	Role    string
	Out     bool
	Service bool
	Reader  bool
}

type reach struct {
	ID      int64
	Factory string
	Account int64
	Maker   string
	Roles   map[string][]string
	People  map[string][]string
	Members []row
	Stand   Stand
}

func reaching(account, maker string, more ...string) string {
	return `(SELECT coalesce(json_agg(` + reachOf(maker, more...) + ` ORDER BY f.account <> ` + account + `, f.id), '[]')
		FROM cloud.factories f LEFT JOIN cloud.described d ON d.factory = f.id
		WHERE -f.id = ` + account + ` OR f.account = ` + account + ` OR EXISTS (SELECT FROM cloud.members m WHERE m.factory = f.id AND m.account = ` + account + ` AND m.ended IS NULL))`
}

func reachOf(maker string, more ...string) string {
	return `json_build_object('ID', f.id, 'Factory', f.name, 'Account', f.account, 'Maker', ` + maker + `, 'Roles', d.roles, 'People', d.people,
		'Members', (SELECT json_agg(json_build_object('Account', m.account, 'Name', m.name, 'Role', m.role, 'Out', m.ended IS NOT NULL, 'Service', m.service, 'Reader', m.reader) ORDER BY m.joined, m.name)
			FROM cloud.members m WHERE m.factory = f.id)` + strings.Join(append([]string{""}, more...), ", ") + `)`
}

func (r reach) access(account int64) (a Access, ok bool) {
	a = Access{Factory: r.Factory, Maker: r.Account, Out: map[string]bool{}, Stand: r.Stand, id: r.ID}
	maker := r.Maker
	a.makes = !slices.ContainsFunc(r.Members, func(m row) bool { return m.Account == r.Account })
	if a.makes {
		a.Members = append(a.Members, staff.Member{Name: r.Maker})
	}
	if a.makes && account == r.Account {
		a.Name, ok = r.Maker, true
	}
	for _, m := range r.Members {
		if m.Account == r.Account {
			maker = m.Name
		}
		if m.Out {
			a.Out[m.Name] = true
			continue
		}
		a.Members = append(a.Members, staff.Member{Name: m.Name, Role: m.Role, Service: m.Service, Reader: m.Reader})
		if m.Account == account {
			a.Name, ok = m.Name, true
		}
	}
	a.crew = staff.Staff{Roles: r.Roles, People: r.People, Members: a.Members, Out: a.Out, Maker: maker}
	for _, m := range a.Members {
		if m.Name == a.Name {
			a.Role = a.crew.RoleOf(m)
		}
	}
	a.Rights = a.crew.Rights(a.Name)
	if account == checkOf(r.ID) {
		a.Name, a.Role, ok = aCheck, "", true
		a.Rights = slices.DeleteFunc(staff.Rights(), func(right string) bool { return !staff.Gives([]string{staff.See}, right) })
	}
	return a, ok
}

func accesses(all []reach, account int64) (found []Access) {
	for _, r := range all {
		if a, ok := r.access(account); ok && len(a.Rights) != 0 && !slices.ContainsFunc(found, func(o Access) bool { return o.Factory == a.Factory }) {
			found = append(found, a)
		}
	}
	return found
}

func accessTo(ctx context.Context, q querier, account int64, factory, maker string) (a Access, err error) {
	var all []reach
	if err := q.QueryRow(ctx, "SELECT "+reaching("$1", maker), account).Scan(&all); err != nil {
		return a, err
	}
	found := accesses(all, account)
	i := slices.IndexFunc(found, func(a Access) bool { return a.Factory == factory })
	if i < 0 {
		return a, cloud.ErrNotFound
	}
	return found[i], nil
}

func machineIn(ctx context.Context, q querier, account int64, factory string) (Access, error) {
	a, err := accessTo(ctx, q, account, factory, untoldMaker)
	if err != nil {
		return a, err
	}
	return a.ofMachine(account)
}

func (a Access) ofMachine(account int64) (Access, error) {
	if a.makes && a.Maker == account {
		a.Rights = staff.Rights()
	}
	if len(a.duties()) == 0 {
		return a, cloud.ErrNotFound
	}
	return a, nil
}

func (a Access) Content(sum string) string { return fmt.Sprintf("%d/%s", a.id, sum) }

var ErrNoContent = cloud.Refuse(http.StatusNotFound, "the server holds no such content")

func (h *Hub) Content(ctx context.Context, who Machine, factory, sum string) (key string, err error) {
	a, err := machineIn(ctx, h.pool, who.Account, factory)
	if err != nil {
		return "", err
	}
	if !ledger.IsSHA256(sum) {
		return "", ErrNoContent
	}
	var away bool
	if err := h.pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.detached WHERE factory = $1 AND sha256 = $2) AND NOT "+stillHas, a.id, sum).Scan(&away); err != nil {
		return "", err
	}
	if away {
		return "", ErrNoContent
	}
	return a.Content(sum), nil
}

func (a Access) duties() []string {
	return slices.DeleteFunc(staff.Duties(), func(duty string) bool { return !a.May(staff.Needs(duty)) })
}

func (s *Server) access(ctx context.Context, q querier, account int64, factory string) (Access, error) {
	return accessTo(ctx, q, account, factory, calledMaker)
}

func (f *factory) described(ctx context.Context, fresh []ledger.Event) error {
	for _, e := range slices.Backward(fresh) {
		if e.Operation != staff.Applied {
			continue
		}
		var said struct {
			Set struct{ Roles, People map[string][]string }
		}
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
			return nil
		}
		roles, err := json.Marshal(said.Set.Roles)
		if err != nil {
			return err
		}
		people, err := json.Marshal(said.Set.People)
		if err != nil {
			return err
		}
		_, err = f.tx.Exec(ctx, `INSERT INTO cloud.described (factory, sequence, roles, people) VALUES ($1, $2, $3, $4)
			ON CONFLICT (factory) DO UPDATE SET sequence = $2, roles = $3, people = $4`, f.id, int64(e.Sequence), string(roles), string(people))
		return err
	}
	return nil
}

func (s *Server) Crew(ctx context.Context, who Holder, factory string, changes bool) (c cloud.Crew, err error) {
	if _, err := s.manages(ctx, who, factory, changes, "the invitations"); err != nil {
		return c, err
	}
	return s.Members(ctx, who.ID, factory)
}

func (s *Server) Members(ctx context.Context, account int64, factory string) (c cloud.Crew, err error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return c, err
	}
	if !a.May(staff.Manage) {
		return c, cloud.ErrNotFound
	}
	c.Roles, c.Rights = a.crew.Described(), map[string][]string{}
	for _, role := range c.Roles {
		c.Rights[role] = slices.DeleteFunc(staff.Rights(), func(right string) bool { return !staff.Gives(a.crew.Roles[role], right) })
	}
	if err := s.pool.QueryRow(ctx, "SELECT keys FROM cloud.factories WHERE id = $1", a.id).Scan(&c.Keys); err != nil {
		return c, err
	}
	rows, err := s.pool.Query(ctx, `SELECT coalesce(m.name, a.principal), CASE WHEN m.key IS NOT NULL THEN '' ELSE a.email END,
			CASE WHEN m.service THEN greatest(v.at, (SELECT max(p.made) FROM cloud.acts p WHERE p.factory = $1 AND p.account = a.id)) ELSE v.at END
		FROM cloud.accounts a LEFT JOIN cloud.members m ON m.account = a.id AND m.factory = $1
		LEFT JOIN cloud.visits v ON v.account = a.id AND v.factory = $1 WHERE m.ended IS NULL AND (m.factory = $1 OR a.id = $2)`, a.id, a.Maker)
	if err != nil {
		return c, err
	}
	known := map[string]cloud.Person{}
	var name, address string
	var last *time.Time
	if _, err := pgx.ForEachRow(rows, []any{&name, &address, &last}, func() error {
		p := cloud.Person{Address: address}
		if last != nil {
			p.Last = *last
		}
		known[name] = p
		return nil
	}); err != nil {
		return c, err
	}
	if rows, err = s.pool.Query(ctx, "SELECT id, '', name, role, by, address, expires, state, why, stood FROM cloud.invitations i WHERE factory = $1 AND "+openInvite+" ORDER BY made, id", a.id); err != nil {
		return c, err
	}
	if c.Invitations, err = pgx.CollectRows(rows, pgx.RowToStructByPos[cloud.Invitation]); err != nil {
		return c, err
	}
	for i, m := range a.Members {
		p := known[m.Name]
		p.Name, p.Role, p.Rights, p.Service, p.Reader = m.Name, a.crew.RoleOf(m), a.crew.Rights(m.Name), m.Service, m.Reader
		if len(c.Roles) == 0 {
			p.Role = ""
		}
		if err := a.without(m.Name, a.left(i)); err != nil {
			p.Stays = err.Error()
		}
		p.Roles = slices.DeleteFunc(slices.Clone(c.Roles), func(role string) bool {
			return m.Reader || a.without(m.Name, a.given(i, role)) != nil || m.Service && a.posts(role) != nil
		})
		c.People = append(c.People, p)
	}
	return c, nil
}

func (s *Server) Visit(ctx context.Context, account int64, a Access) error {
	_, err := s.pool.Exec(ctx, visited, a.id, account)
	return err
}

func (a Access) left(i int) []staff.Member {
	return slices.Delete(slices.Clone(a.Members), i, i+1)
}

func (a Access) given(i int, role string) []staff.Member {
	after := slices.Clone(a.Members)
	after[i].Role = role
	return after
}

func (s *Server) managing(ctx context.Context, account int64, factory string, do func(tx pgx.Tx, by Access) error) error {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return err
	}
	return s.inTurn(ctx, a.id, func(tx pgx.Tx) error {
		by, err := s.access(ctx, tx, account, factory)
		if err != nil {
			return err
		}
		if !by.May(staff.Manage) {
			return cloud.ErrNotFound
		}
		return do(tx, by)
	})
}

func (a Access) maker() string {
	if a.makes {
		return a.Members[0].Name
	}
	return ""
}

func (a Access) records(ctx context.Context, tx pgx.Tx, account int64, by, op string, who staff.Member, was string) error {
	var id [16]byte
	rand.Read(id[:])
	act := cloud.Act{ID: "act_" + hex.EncodeToString(id[:]), What: cloud.ActMember, About: who.Name, To: op, At: who.Role, Reason: was, Maker: a.maker(), Service: who.Service, Reader: who.Reader}
	text, err := json.Marshal(act)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, $5, $6)", a.id, act.ID, account, by, who.Name, string(text))
	return err
}

func refused(format string, args ...any) error {
	return cloud.Refuse(http.StatusConflict, format, args...)
}

func (a Access) takes(role string) error {
	all := a.crew.Described()
	switch {
	case len(all) == 0:
		return refused("The settings of this factory describe no role, so no member can be added. Describe the roles under roles in satelle.toml, and apply it.")
	case !slices.Contains(all, role):
		return refused("The settings of this factory describe no role %q. The roles are %s.", role, strings.Join(all, ", "))
	}
	return nil
}

func (a Access) names(name string) error {
	switch {
	case name == "" || len(name) > 255 || strings.Contains(name, "@") || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) || unicode.IsSpace(r) }):
		return refused("A name is one word that can be shown, without a space or an @. The others of the factory see it.")
	case name == staff.Orchestrator || slices.Contains(a.crew.Described(), name):
		return refused("%s is the name of a role, and a member has another name.", name)
	}
	return nil
}

func elsewhere(ctx context.Context, q querier, account, factory int64, name string) (is bool, err error) {
	var all []reach
	if err := q.QueryRow(ctx, "SELECT "+reaching("$1", calledMaker), account).Scan(&all); err != nil {
		return false, err
	}
	return slices.ContainsFunc(all, func(r reach) bool { return r.Factory == name && r.ID != factory }), nil
}

func (a Access) admits(ctx context.Context, tx pgx.Tx, address, name string) (known int64, err error) {
	if err := a.names(name); err != nil {
		return 0, err
	}
	if of, err := mail.ParseAddress(address); err != nil || of.Address != address {
		return 0, refused("That is no address of a person or a service.")
	}
	var member, open bool
	var was, holder string
	err = tx.QueryRow(ctx, `WITH a AS (SELECT id FROM cloud.accounts WHERE lower(btrim(email)) = lower($2) ORDER BY id = $4 DESC, id LIMIT 1)
		SELECT coalesce((SELECT id FROM a), 0),
			EXISTS (SELECT FROM cloud.members m JOIN a ON a.id = m.account WHERE m.factory = $1 AND m.ended IS NULL),
			coalesce((SELECT m.name FROM cloud.members m JOIN a ON a.id = m.account WHERE m.factory = $1), ''),
			coalesce((SELECT m.name FROM cloud.members m WHERE m.factory = $1 AND m.name = $3 AND m.account IS DISTINCT FROM (SELECT id FROM a)), ''),
			EXISTS (SELECT FROM cloud.invitations i WHERE i.factory = $1 AND (i.name = $3 OR lower(i.address) = lower($2)) AND `+openInvite+`)`,
		a.id, address, name, a.Maker).Scan(&known, &member, &was, &holder, &open)
	if err != nil {
		return 0, err
	}
	switch {
	case member || a.makes && known == a.Maker:
		return 0, refused("Whoever has that address is a member already.")
	case was != "" && was != name:
		return 0, refused("Whoever has that address was a member as %s, and joins again by that name.", was)
	case holder != "" || name == a.maker():
		return 0, refused("Another person has or had the name %s in this factory, and what they raised goes by it. Give another name.", name)
	case open:
		return 0, refused("An invitation for that name or address is open. Take it back first.")
	}
	if known != 0 {
		if is, err := elsewhere(ctx, tx, known, a.id, a.Factory); err != nil {
			return 0, err
		} else if is {
			return 0, refused("Whoever has that address can open another factory that is called %s, and this server could not tell the two apart for them.", a.Factory)
		}
	}
	return known, nil
}

func (a Access) invites(ctx context.Context, tx pgx.Tx, account int64, address, name, role, secret string, mails bool) error {
	if err := a.takes(role); err != nil {
		return err
	}
	if _, err := a.admits(ctx, tx, address, name); err != nil {
		return err
	}
	var state string
	var mailed *string
	if mails {
		state, mailed = staff.Waits, &secret
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cloud.invitations (factory, hash, address, name, role, by, expires, state, secret, next)
		VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp() + $7::interval, $8, $9, clock_timestamp())`, a.id, hash(secret), address, name, role, a.Name, InvitationLife, state, mailed); err != nil {
		return err
	}
	return a.records(ctx, tx, account, a.Name, staff.Invited, staff.Member{Name: name, Role: role}, "")
}

func (s *Server) Invite(ctx context.Context, account int64, factory, address, name, role string, mails bool) (string, error) {
	address, name = strings.TrimSpace(address), strings.TrimSpace(name)
	secret := Secret()
	return secret, s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		return by.invites(ctx, tx, account, address, name, role, secret, mails)
	})
}

func (a Access) withdraws(ctx context.Context, tx pgx.Tx, invitation int64) (address string, who staff.Member, err error) {
	err = tx.QueryRow(ctx, "UPDATE cloud.invitations i SET ended = clock_timestamp(), "+emptiedInvite+" FROM (SELECT id, address FROM cloud.invitations) was WHERE was.id = i.id AND i.id = $1 AND i.factory = $2 AND "+openInvite+
		" RETURNING was.address, i.name, i.role", invitation, a.id).Scan(&address, &who.Name, &who.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		err = refused("That invitation is not open any more.")
	}
	return address, who, err
}

func (s *Server) Again(ctx context.Context, account int64, factory string, invitation int64) (string, error) {
	secret := Secret()
	return secret, s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		address, who, err := by.withdraws(ctx, tx, invitation)
		if err != nil {
			return err
		}
		if err := by.invites(ctx, tx, account, address, who.Name, who.Role, secret, true); err != nil {
			return err
		}
		lifted, err := tx.Exec(ctx, "DELETE FROM cloud.stopped WHERE factory = $1 AND address = lower($2)", by.id, address)
		if err != nil || lifted.RowsAffected() == 0 {
			return err
		}
		return by.resumes(ctx, tx, account)
	})
}

func (s *Server) Register(ctx context.Context, account int64, factory, address, name, role string) error {
	address, name = strings.TrimSpace(address), strings.TrimSpace(name)
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		if err := by.serves(role); err != nil {
			return err
		}
		of, err := by.admits(ctx, tx, address, name)
		if err != nil {
			return err
		}
		if of == 0 {
			err := tx.QueryRow(ctx, "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('service', gen_random_uuid()::text, $1, gen_random_uuid()::text) RETURNING id", address).Scan(&of)
			if err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cloud.members (factory, account, name, role, service) VALUES ($1, $2, $3, $4, true)
			ON CONFLICT (factory, account) DO UPDATE SET role = $4, service = true, joined = clock_timestamp(), ended = NULL`, by.id, of, name, role); err != nil {
			return err
		}
		return by.records(ctx, tx, account, by.Name, staff.Joined, staff.Member{Name: name, Role: role, Service: true}, "")
	})
}

func (s *Server) Withdraw(ctx context.Context, account int64, factory string, invitation int64) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		_, who, err := by.withdraws(ctx, tx, invitation)
		if err != nil {
			return err
		}
		return by.records(ctx, tx, account, by.Name, staff.Withdrawn, who, "")
	})
}

const invited = "i.hash = $1 AND " + openInvite + " AND lower(btrim(i.address)) = (SELECT lower(btrim(email)) FROM cloud.accounts WHERE id = $2)"

func (s *Server) Invitation(ctx context.Context, account int64, secret string) (i cloud.Invitation, err error) {
	err = s.pool.QueryRow(ctx, "SELECT f.name, i.name, i.role, i.by, i.expires FROM cloud.invitations i JOIN cloud.factories f ON f.id = i.factory WHERE "+invited,
		hash(secret), account).Scan(&i.Factory, &i.Name, &i.Role, &i.By, &i.Expires)
	return i, missing(err)
}

func (s *Server) Accept(ctx context.Context, account int64, secret string) (factory string, err error) {
	var id, maker int64
	if err := s.pool.QueryRow(ctx, "SELECT f.id, f.name, f.account FROM cloud.invitations i JOIN cloud.factories f ON f.id = i.factory WHERE "+invited, hash(secret), account).Scan(&id, &factory, &maker); err != nil {
		return "", missing(err)
	}
	return factory, s.inTurn(ctx, id, func(tx pgx.Tx) error {
		var name, role string
		if err := tx.QueryRow(ctx, "UPDATE cloud.invitations i SET used = clock_timestamp(), "+emptiedInvite+" WHERE "+invited+" RETURNING name, role", hash(secret), account).Scan(&name, &role); err != nil {
			return missing(err)
		}
		of, err := s.access(ctx, tx, maker, factory)
		switch {
		case errors.Is(err, cloud.ErrNotFound):
			of = Access{id: id}
		case err != nil:
			return err
		case len(of.crew.Described()) == 0:
			return refused("The settings of this factory describe no role any more, so nobody can join it. Ask whoever invited you.")
		}
		if is, err := elsewhere(ctx, tx, account, id, factory); err != nil {
			return err
		} else if is {
			return refused("You can open another factory that is called %s, and this server could not tell the two apart for you.", factory)
		}
		err = tx.QueryRow(ctx, `INSERT INTO cloud.members AS m (factory, account, name, role) SELECT $1::bigint, $2::bigint, $3::text, $4::text WHERE $2 <> $5::bigint OR EXISTS (SELECT FROM cloud.members WHERE factory = $1 AND account = $2)
			ON CONFLICT (factory, account) DO UPDATE SET role = $4, service = false, joined = clock_timestamp(), ended = NULL WHERE m.ended IS NOT NULL RETURNING m.name`, id, account, name, role, maker).Scan(&name)
		if err != nil {
			return missing(err)
		}
		return of.records(ctx, tx, account, name, staff.Joined, staff.Member{Name: name, Role: role}, "")
	})
}

func (s *Server) changing(ctx context.Context, account int64, factory, name string, do func(tx pgx.Tx, by Access, i int) error) error {
	return s.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		i := slices.IndexFunc(by.Members, func(m staff.Member) bool { return m.Name == name })
		if i < 0 {
			return refused("There is no member %s.", name)
		}
		if by.makes && i == 0 {
			if _, err := tx.Exec(ctx, "INSERT INTO cloud.members (factory, account, name, role, joined) VALUES ($1, $2, $3, $4, '-infinity')", by.id, by.Maker, name, by.crew.RoleOf(by.Members[0])); err != nil {
				return err
			}
		}
		return do(tx, by, i)
	})
}

func (a Access) without(name string, members []staff.Member) error {
	crew := a.crew
	if crew.Members = members; !crew.Managed() {
		return refused("%s is the last member with the right manage, and one always has it. Give that right to another member first.", name)
	}
	return nil
}

func (s *Server) SetRole(ctx context.Context, account int64, factory, name, role string) error {
	return s.changing(ctx, account, factory, name, func(tx pgx.Tx, by Access, i int) error {
		if err := by.takes(role); err != nil {
			return err
		}
		if by.Members[i].Reader {
			return refused("A reader has no role.")
		}
		if by.Members[i].Service {
			if err := by.posts(role); err != nil {
				return err
			}
		}
		was := by.crew.RoleOf(by.Members[i])
		if by.Members[i].Role == role {
			return nil
		}
		if err := by.without(name, by.given(i, role)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE cloud.members SET role = $3 WHERE factory = $1 AND name = $2", by.id, name, role); err != nil {
			return err
		}
		return by.records(ctx, tx, account, by.Name, staff.Changed, by.given(i, role)[i], was)
	})
}

func (s *Server) TakeOut(ctx context.Context, account int64, factory, name string) error {
	return s.changing(ctx, account, factory, name, func(tx pgx.Tx, by Access, i int) error {
		if err := by.without(name, by.left(i)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `WITH gone AS (UPDATE cloud.members SET ended = clock_timestamp(), key = NULL WHERE factory = $1 AND name = $2 RETURNING account),
			unseen AS (DELETE FROM cloud.visits WHERE factory = $1 AND account IN (SELECT account FROM gone)),
			unlisted AS (DELETE FROM cloud.cleared WHERE factory = $1 AND account IN (SELECT account FROM gone)),
			uncleared AS (UPDATE cloud.issue_entries SET account = NULL WHERE factory = $1 AND account IN (SELECT account FROM gone))
			DELETE FROM cloud.client_factories WHERE factory = $1 AND client IN (SELECT c.id FROM cloud.clients c JOIN gone ON gone.account = c.account)`, by.id, name); err != nil {
			return err
		}
		return by.records(ctx, tx, account, by.Name, staff.Left, staff.Member{Name: name, Service: by.Members[i].Service, Reader: by.Members[i].Reader}, by.crew.RoleOf(by.Members[i]))
	})
}
