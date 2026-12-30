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
	if who.Factory != "" && who.Factory != factory {
		return l, cloud.Refuse(http.StatusForbidden, "this machine is signed in with a key for the factory %s only", who.Factory)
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

func (g GitHub) Connect(ctx context.Context, account int64, factory, browser string, installation int64) error {
	return g.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		var owner string
		err := tx.QueryRow(ctx, "SELECT owner FROM cloud.github_offers WHERE factory = $1 AND browser = $2 AND installation = $3 AND until > clock_timestamp()", by.id, hash(browser), installation).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return refused("GitHub has not named this installation in this browser in the last %d minutes. Open the page GitHub of the factory, and choose it at GitHub again.", int(GitHubOffer.Minutes()))
		}
		if err != nil {
			return err
		}
		done, err := tx.Exec(ctx, "INSERT INTO cloud.github (factory, installation, owner) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING", by.id, installation, owner)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return refused("This factory is connected to an installation already. Disconnect it first.")
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.github_offers WHERE factory = $1 AND browser = $2", by.id, hash(browser)); err != nil {
			return err
		}
		return by.notes(ctx, tx, account, cloud.ActGitHub, GitHubConnected, owner)
	})
}

func (g GitHub) Choose(ctx context.Context, account int64, factory string, installation int64, chosen []cloud.GitHubRepository) error {
	return g.managing(ctx, account, factory, func(tx pgx.Tx, by Access) error {
		if _, err := tx.Exec(ctx, "LOCK TABLE cloud.github_repositories IN SHARE ROW EXCLUSIVE MODE"); err != nil {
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
		var added []string
		for _, r := range chosen {
			var holds int64
			var fresh bool
			if err := tx.QueryRow(ctx, `WITH held AS (SELECT FROM cloud.github_repositories WHERE repository = $1)
				INSERT INTO cloud.github_repositories AS r (repository, factory, name) VALUES ($1, $2, $3)
				ON CONFLICT (repository) DO UPDATE SET name = CASE WHEN r.factory = $2 THEN $3 ELSE r.name END RETURNING factory, NOT EXISTS (SELECT FROM held)`, r.ID, by.id, r.Name).Scan(&holds, &fresh); err != nil {
				return err
			}
			if holds != by.id {
				return refused("%s belongs to another factory, and a repository belongs to one. Nothing was saved.", r.Name)
			}
			if fresh {
				added = append(added, r.Name)
			}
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
