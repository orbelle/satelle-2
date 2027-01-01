package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	GitHubOffer = 10 * time.Minute

	GitHubConnected    = "connected"
	GitHubDisconnected = "disconnected"
	GitHubAdded        = "added"
	GitHubRemoved      = "removed"
	GitHubLabel        = "label"
)

type GitHub struct{ *Server }

func (s *Server) GitHub() GitHub { return GitHub{s} }

func (g GitHub) Link(ctx context.Context, account int64, factory, browser string) (l cloud.GitHubLink, err error) {
	a, err := g.managed(ctx, account, factory)
	if err != nil {
		return l, err
	}
	if l, err = g.connection(ctx, a); err != nil || l.Installation != 0 {
		return l, err
	}
	rows, err := g.pool.Query(ctx, "SELECT installation, owner FROM cloud.github_offers WHERE factory = $1 AND browser = $2 AND until > clock_timestamp() ORDER BY lower(owner), installation", a.id, hash(browser))
	if err != nil {
		return l, err
	}
	l.Offers, err = pgx.CollectRows(rows, pgx.RowToStructByPos[cloud.GitHubInstallation])
	return l, err
}

func (g GitHub) Connected(ctx context.Context, who Holder, factory string) (l cloud.GitHubLink, err error) {
	if err := who.reaches(factory); err != nil {
		return l, err
	}
	a, err := machineIn(ctx, g.pool, who.ID, factory)
	if err != nil {
		return l, err
	}
	if err := joinedStill(ctx, g.pool, a.id, who.Host); err != nil {
		return l, err
	}
	if !a.May(staff.Needs(staff.Lead)) && !a.May(staff.Needs(staff.Work)) {
		return l, cloud.Refuse(http.StatusForbidden, "this machine may not lead or work in the factory %s, for %s has neither the right %s nor %s there", factory, a.Name, staff.Needs(staff.Lead), staff.Needs(staff.Work))
	}
	return g.connection(ctx, a)
}

func (g GitHub) Held(ctx context.Context, who Holder, factory string, changes bool) (l cloud.GitHubLink, err error) {
	if err := who.reaches(factory); err != nil {
		return l, err
	}
	a, err := g.access(ctx, g.pool, who.ID, factory)
	if err != nil {
		return l, err
	}
	if err := joinedStill(ctx, g.pool, a.id, who.Host); err != nil {
		return l, err
	}
	switch {
	case !a.May(staff.Manage) && a.May(staff.See):
		return l, cloud.Refuse(http.StatusForbidden, "%s has not got the right %s in the factory %s, and nothing was changed", a.Name, staff.Manage, factory)
	case !a.May(staff.Manage):
		return l, cloud.ErrNotFound
	case changes && who.Works:
		return l, cloud.Refuse(http.StatusForbidden, "this machine is signed in for work only, and changes nothing of GitHub")
	}
	return g.connection(ctx, a)
}

func (g GitHub) Installations(ctx context.Context, who Holder) ([]cloud.GitHubInstallation, error) {
	return installations(ctx, g.pool, who)
}

func installations(ctx context.Context, q querier, who Holder) ([]cloud.GitHubInstallation, error) {
	a, err := reads(ctx, q, who)
	if err != nil {
		return nil, err
	}
	var managed []int64
	for _, in := range a.Access {
		if in.May(staff.Manage) {
			managed = append(managed, in.id)
		}
	}
	rows, err := q.Query(ctx, "SELECT installation, max(owner) FROM cloud.github WHERE factory = ANY($1) GROUP BY installation ORDER BY installation", managed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cloud.GitHubInstallation])
}

func (g GitHub) connection(ctx context.Context, a Access) (l cloud.GitHubLink, err error) {
	err = g.pool.QueryRow(ctx, "SELECT installation, owner, label FROM cloud.github WHERE factory = $1", a.id).Scan(&l.Installation, &l.Account, &l.Label)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	rows, err := g.pool.Query(ctx, "SELECT repository, name FROM cloud.github_repositories WHERE factory = $1 ORDER BY lower(name)", a.id)
	if err != nil {
		return l, err
	}
	l.Repositories, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (r cloud.GitHubRepository, err error) {
		r.Connected = true
		return r, row.Scan(&r.ID, &r.Name)
	})
	return l, err
}

func (g GitHub) Elsewhere(ctx context.Context, account int64, factory string, repositories []int64) ([]int64, error) {
	a, err := g.managed(ctx, account, factory)
	if err != nil {
		return nil, err
	}
	rows, err := g.pool.Query(ctx, "SELECT repository FROM cloud.github_repositories WHERE repository = ANY($2) AND factory <> $1", a.id, repositories)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (g GitHub) Offer(ctx context.Context, account int64, factory, browser string, reached []cloud.GitHubInstallation) error {
	return g.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.github_offers WHERE factory = $1 AND (browser = $2 OR until < clock_timestamp())", by.id, hash(browser)); err != nil {
			return err
		}
		for _, i := range reached {
			if _, err := tx.Exec(ctx, "INSERT INTO cloud.github_offers (factory, browser, installation, owner, until) VALUES ($1, $2, $3, $4, clock_timestamp() + $5::interval) ON CONFLICT DO NOTHING",
				by.id, hash(browser), i.ID, i.Account, GitHubOffer); err != nil {
				return err
			}
		}
		return nil
	})
}

func (g GitHub) Connect(ctx context.Context, account int64, factory, browser string, reached []cloud.GitHubInstallation, installation int64, named []cloud.GitHubRepository) error {
	return g.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		if _, err := tx.Exec(ctx, lockRepositories); err != nil {
			return err
		}
		to := cloud.GitHubInstallation{ID: installation}
		if i := slices.IndexFunc(reached, func(r cloud.GitHubInstallation) bool { return r.ID == installation }); i >= 0 {
			to = reached[i]
		} else if err := tx.QueryRow(ctx, "SELECT owner FROM cloud.github_offers WHERE factory = $1 AND browser = $2 AND installation = $3 AND until > clock_timestamp()", by.id, hash(browser), installation).Scan(&to.Account); errors.Is(err, pgx.ErrNoRows) {
			return refused("GitHub has not named this installation in this browser in the last %d minutes. Open the page GitHub of the factory, and choose it at GitHub again.", int(GitHubOffer.Minutes()))
		} else if err != nil {
			return err
		}
		if err := by.connects(ctx, tx, account, to); err != nil {
			return err
		}
		if err := by.adds(ctx, tx, account, named); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM cloud.github_offers WHERE factory = $1 AND browser = $2", by.id, hash(browser))
		return err
	})
}

func (a Access) adds(ctx context.Context, tx pgx.Tx, account int64, chosen []cloud.GitHubRepository) error {
	added, _, err := a.claims(ctx, tx, chosen)
	if err != nil || len(added) == 0 {
		return err
	}
	return a.notes(ctx, tx, account, cloud.ActGitHub, GitHubAdded, listed(added))
}

func (a Access) connects(ctx context.Context, tx pgx.Tx, account int64, to cloud.GitHubInstallation) error {
	done, err := tx.Exec(ctx, "INSERT INTO cloud.github (factory, installation, owner) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING", a.id, to.ID, to.Account)
	if err != nil {
		return err
	}
	if done.RowsAffected() == 0 {
		return refused("This factory is connected to an installation already. Disconnect it first.")
	}
	return a.notes(ctx, tx, account, cloud.ActGitHub, GitHubConnected, to.Account)
}

const lockRepositories = "LOCK TABLE cloud.github_repositories IN SHARE ROW EXCLUSIVE MODE"

func (a Access) claims(ctx context.Context, tx pgx.Tx, chosen []cloud.GitHubRepository) (added, elsewhere []string, err error) {
	for _, r := range chosen {
		var holds int64
		var fresh bool
		if err := tx.QueryRow(ctx, `WITH held AS (SELECT FROM cloud.github_repositories WHERE repository = $1)
			INSERT INTO cloud.github_repositories AS r (repository, factory, name) VALUES ($1, $2, $3)
			ON CONFLICT (repository) DO UPDATE SET name = CASE WHEN r.factory = $2 THEN $3 ELSE r.name END RETURNING factory, NOT EXISTS (SELECT FROM held)`, r.ID, a.id, r.Name).Scan(&holds, &fresh); err != nil {
			return nil, nil, err
		}
		if holds != a.id {
			elsewhere = append(elsewhere, r.Name)
		} else if fresh {
			added = append(added, r.Name)
		}
	}
	return added, elsewhere, nil
}

func (g GitHub) Add(ctx context.Context, who Holder, factory string, to cloud.GitHubInstallation, chosen []cloud.GitHubRepository) error {
	return g.managing(ctx, who.ID, factory, func(tx pgx.Tx, by Access) error {
		if _, err := tx.Exec(ctx, lockRepositories); err != nil {
			return err
		}
		var held int64
		err := tx.QueryRow(ctx, "SELECT installation FROM cloud.github WHERE factory = $1", by.id).Scan(&held)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			reached, err := installations(ctx, tx, who)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(reached, func(i cloud.GitHubInstallation) bool { return i.ID == to.ID }) {
				return refused("No factory that %s manages, and that this sign-in reaches, is connected to this installation, and nothing was changed.", by.Name)
			}
			if err := by.connects(ctx, tx, who.ID, to); err != nil {
				return err
			}
		case err != nil:
			return err
		case held != to.ID:
			return refused("The connection has changed meanwhile, and nothing was saved.")
		}
		return by.adds(ctx, tx, who.ID, chosen)
	})
}

func (g GitHub) Remove(ctx context.Context, account int64, factory string, repository int64) error {
	return g.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var name string
		err := tx.QueryRow(ctx, "DELETE FROM cloud.github_repositories WHERE factory = $1 AND repository = $2 RETURNING name", by.id, repository).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return refused("The repository does not belong to this factory, and nothing was changed.")
		}
		if err != nil {
			return err
		}
		return by.notes(ctx, tx, account, cloud.ActGitHub, GitHubRemoved, name)
	})
}

func (g GitHub) Choose(ctx context.Context, account int64, factory string, installation int64, chosen []cloud.GitHubRepository) error {
	return g.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		if _, err := tx.Exec(ctx, lockRepositories); err != nil {
			return err
		}
		var same bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM cloud.github WHERE factory = $1 AND installation = $2)", by.id, installation).Scan(&same); err != nil {
			return err
		}
		if !same {
			return refused("The connection has changed meanwhile, and nothing was saved. Open the page again.")
		}
		ids := make([]int64, 0, len(chosen))
		for _, r := range chosen {
			ids = append(ids, r.ID)
		}
		removed, err := namesIn(tx.Query(ctx, "DELETE FROM cloud.github_repositories WHERE factory = $1 AND repository <> ALL($2) RETURNING name", by.id, ids))
		if err != nil {
			return err
		}
		added, elsewhere, err := by.claims(ctx, tx, chosen)
		if err != nil {
			return err
		}
		if len(elsewhere) != 0 {
			return refused("%s belongs to another factory, and a repository belongs to one. Nothing was saved.", elsewhere[0])
		}
		for _, did := range []struct {
			what  string
			names []string
		}{{GitHubAdded, added}, {GitHubRemoved, removed}} {
			if len(did.names) == 0 {
				continue
			}
			if err := by.notes(ctx, tx, account, cloud.ActGitHub, did.what, listed(did.names)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (g GitHub) Name(ctx context.Context, account int64, factory, label string) error {
	return g.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var was string
		err := tx.QueryRow(ctx, "SELECT label FROM cloud.github WHERE factory = $1", by.id).Scan(&was)
		if errors.Is(err, pgx.ErrNoRows) {
			return refused("This factory is not connected to GitHub.")
		}
		if err != nil || was == label {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE cloud.github SET label = $2 WHERE factory = $1", by.id, label); err != nil {
			return err
		}
		return by.notes(ctx, tx, account, cloud.ActGitHub, GitHubLabel, label)
	})
}

const connectedTo = " FROM cloud.github g JOIN cloud.github_repositories r ON r.factory = g.factory JOIN cloud.factories f ON f.id = g.factory WHERE g.installation = $1 AND r.repository = $2"

func (g GitHub) Labelled(ctx context.Context, installation, repository int64) (label string, found bool, err error) {
	err = g.pool.QueryRow(ctx, "SELECT g.label"+connectedTo, installation, repository).Scan(&label)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return label, err == nil, err
}

func (g GitHub) Raise(ctx context.Context, installation, repository int64, act cloud.Act) error {
	text, err := json.Marshal(act)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		var factory int64
		err := tx.QueryRow(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT f.id, $3, f.account, $4, '', $5"+connectedTo+" ON CONFLICT DO NOTHING RETURNING factory",
			installation, repository, act.ID, ledger.KindSatelle, string(text)).Scan(&factory)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return cmp.Or(err, raisesAll(ctx, tx, factory))
	})
}

func (g GitHub) Disconnect(ctx context.Context, account int64, factory string) error {
	return g.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var what string
		err := tx.QueryRow(ctx, "DELETE FROM cloud.github WHERE factory = $1 RETURNING owner", by.id).Scan(&what)
		if errors.Is(err, pgx.ErrNoRows) {
			return refused("This factory is not connected to GitHub.")
		}
		if err != nil {
			return err
		}
		names, err := namesIn(tx.Query(ctx, "DELETE FROM cloud.github_repositories WHERE factory = $1 RETURNING name", by.id))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.github_offers WHERE factory = $1", by.id); err != nil {
			return err
		}
		if len(names) != 0 {
			what += ": " + listed(names)
		}
		return by.notes(ctx, tx, account, cloud.ActGitHub, GitHubDisconnected, what)
	})
}

func namesIn(rows pgx.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func listed(names []string) string { return strings.Join(slices.Sorted(slices.Values(names)), ", ") }
