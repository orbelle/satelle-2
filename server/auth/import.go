package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// A volume that kept its sign-in records as files moves them into Postgres
// once (satelle-server serve --import-auth-files): every record is copied in
// one transaction and the import is recorded, so it never runs again; the
// files are left in place.

// ImportCounts is how many records of each kind an import copied.
type ImportCounts struct {
	Accounts, Bindings, Tokens, Sessions, Codes, Grants, Refresh, Invitations, Clients, Revoked int
}

func (c ImportCounts) String() string {
	return fmt.Sprintf("%d accounts, %d bindings, %d tokens, %d sessions, %d codes, %d grants, %d refresh tokens, %d invitations, %d MCP clients, %d revoked grants",
		c.Accounts, c.Bindings, c.Tokens, c.Sessions, c.Codes, c.Grants, c.Refresh, c.Invitations, c.Clients, c.Revoked)
}

// Import errors: the database already took an import, or already holds
// sign-in records (an import goes only into an empty database).
var (
	ErrImported = errors.New("the auth files were already imported into the database")
	ErrNotEmpty = errors.New("the database already holds sign-in records; auth files are imported only into an empty database")
)

// HasFiles reports whether dir (a volume's auth/ directory) holds any
// sign-in record as a file.
func HasFiles(dir string) (bool, error) {
	for _, sub := range fileSubdirs {
		names, _, err := readAll[struct{}](dir, sub)
		if err != nil {
			return false, err
		}
		if len(names) != 0 {
			return true, nil
		}
	}
	return false, nil
}

// Imported reports when auth files were imported into a Postgres store,
// if they were; a file store never imports.
func (s *Store) Imported() (time.Time, bool, error) {
	p, ok := s.b.(*pg)
	if !ok {
		return time.Time{}, false, nil
	}
	ctx, cancel := p.ctx()
	defer cancel()
	var at time.Time
	err := p.pool.QueryRow(ctx, `SELECT imported FROM auth_imports WHERE id = 1`).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return at.UTC(), true, nil
}

// ImportFiles copies every record under dir (a file store's directory) into
// a Postgres store in one transaction, records the import and returns its
// counts. It refuses with ErrImported once an import is recorded, and with
// ErrNotEmpty when the database holds any record; dir is only read.
func (s *Store) ImportFiles(dir string) (ImportCounts, error) {
	var n ImportCounts
	p, ok := s.b.(*pg)
	if !ok {
		return n, errors.New("auth files are imported only into Postgres")
	}
	accountKeys, accounts, err := readAll[Account](dir, "accounts")
	if err != nil {
		return n, err
	}
	for i, a := range accounts {
		if a.Key() != accountKeys[i] {
			return n, fmt.Errorf("account file %s.json does not hold that account", accountKeys[i])
		}
	}
	_, bindings, err := readAll[Binding](dir, "bindings")
	if err != nil {
		return n, err
	}
	tokenIDs, tokens, err := readAll[Grant](dir, bucketTokens)
	if err != nil {
		return n, err
	}
	sessionIDs, sessions, err := readAll[Grant](dir, bucketSessions)
	if err != nil {
		return n, err
	}
	codeIDs, codes, err := readAll[Code](dir, "codes")
	if err != nil {
		return n, err
	}
	_, signIns, err := readAll[GrantRecord](dir, "grants")
	if err != nil {
		return n, err
	}
	refreshIDs, refreshes, err := readAll[Refresh](dir, bucketRefresh)
	if err != nil {
		return n, err
	}
	invitationIDs, invitations, err := readAll[Invitation](dir, "invitations")
	if err != nil {
		return n, err
	}
	_, clients, err := readAll[MCPClient](dir, "clients")
	if err != nil {
		return n, err
	}
	_, revoked, err := readAll[RevokedGrant](dir, "revoked")
	if err != nil {
		return n, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return n, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockImport); err != nil {
		return n, err
	}
	var imported, held bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_imports)`).Scan(&imported); err != nil {
		return n, err
	}
	if imported {
		return n, ErrImported
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_accounts) OR EXISTS (SELECT 1 FROM auth_bindings)
		OR EXISTS (SELECT 1 FROM auth_grants) OR EXISTS (SELECT 1 FROM auth_codes)
		OR EXISTS (SELECT 1 FROM auth_signin_grants) OR EXISTS (SELECT 1 FROM auth_refresh)
		OR EXISTS (SELECT 1 FROM auth_invitations) OR EXISTS (SELECT 1 FROM auth_mcp_clients)
		OR EXISTS (SELECT 1 FROM auth_revoked_grants)`).Scan(&held); err != nil {
		return n, err
	}
	if held {
		return n, ErrNotEmpty
	}
	for _, a := range accounts {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_accounts (key, namespace, subject, email, email_verified, created, last_sign_in) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			a.Key(), a.Namespace, a.Subject, a.Email, a.EmailVerified, ts(a.Created), ts(a.LastSignIn)); err != nil {
			return n, fmt.Errorf("import account: %w", err)
		}
	}
	for _, b := range bindings {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_bindings (account, principal, owner, created) VALUES ($1, $2, $3, $4)`,
			b.Account, b.Principal, b.Owner, ts(b.Created)); err != nil {
			return n, fmt.Errorf("import binding: %w", err)
		}
	}
	for bucket, gs := range map[string][]Grant{bucketTokens: tokens, bucketSessions: sessions} {
		ids := tokenIDs
		if bucket == bucketSessions {
			ids = sessionIDs
		}
		for i, g := range gs {
			if _, err := tx.Exec(ctx, `INSERT INTO auth_grants (digest, bucket, account, kind, principal, host, item, epoch, dispatcher, parent, grant_id, created, expires) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
				ids[i], bucket, g.Account, g.Kind, g.Principal, g.Host, g.Item, int64(g.Epoch), g.Dispatcher, g.Parent, g.GrantID, ts(g.Created), ts(g.Expires)); err != nil {
				return n, fmt.Errorf("import %s: %w", bucket, err)
			}
		}
	}
	for i, c := range codes {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_codes (digest, account, client_id, redirect_uri, resource, code_challenge, created, expires, client_name, factories, scope) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			codeIDs[i], c.Account, c.ClientID, c.RedirectURI, c.Resource, c.Challenge, ts(c.Created), ts(c.Expires), c.ClientName, texts(c.Factories), c.Scope); err != nil {
			return n, fmt.Errorf("import code: %w", err)
		}
	}
	for _, g := range signIns {
		if !grantID.MatchString(g.ID) {
			return n, fmt.Errorf("grant record %q is not a grant id", g.ID)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO auth_signin_grants (id, account, principal, kind, host, created, last_used, expires, client_id, client_name, factories, scope, signed_in, approved) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
			g.ID, g.Account, g.Principal, g.Kind, g.Host, ts(g.Created), ts(g.LastUsed), nullTS(g.Expires), g.ClientID, g.ClientName, texts(g.Factories), g.Scope, nullTS(g.SignedIn), nullTS(g.Approved)); err != nil {
			return n, fmt.Errorf("import grant: %w", err)
		}
	}
	for i, r := range refreshes {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_refresh (digest, grant_id, created, expires, rotated) VALUES ($1, $2, $3, $4, $5)`,
			refreshIDs[i], r.Grant, ts(r.Created), ts(r.Expires), nullTS(r.Rotated)); err != nil {
			return n, fmt.Errorf("import refresh token: %w", err)
		}
	}
	for i, inv := range invitations {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_invitations (digest, principal, invited_by, created, expires, accepted, account) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			invitationIDs[i], inv.Principal, inv.InvitedBy, ts(inv.Created), ts(inv.Expires), nullTS(inv.Accepted), inv.Account); err != nil {
			return n, fmt.Errorf("import invitation: %w", err)
		}
	}
	for _, c := range clients {
		if _, err := tx.Exec(ctx, `INSERT INTO auth_mcp_clients (id, name, redirect_uris, grant_types, source, created, last_used) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			c.ID, c.Name, texts(c.RedirectURIs), texts(c.GrantTypes), c.Source, ts(c.Created), ts(c.LastUsed)); err != nil {
			return n, fmt.Errorf("import MCP client: %w", err)
		}
	}
	for _, r := range revoked {
		if !grantID.MatchString(r.ID) {
			return n, fmt.Errorf("revoked grant record %q is not a grant id", r.ID)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO auth_revoked_grants (id, account, client_id, client_name, factories, scope, created, revoked) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			r.ID, r.Account, r.ClientID, r.ClientName, texts(r.Factories), r.Scope, ts(r.Created), ts(r.Revoked)); err != nil {
			return n, fmt.Errorf("import revoked grant: %w", err)
		}
	}
	n = ImportCounts{Accounts: len(accounts), Bindings: len(bindings), Tokens: len(tokens), Sessions: len(sessions), Codes: len(codes), Grants: len(signIns), Refresh: len(refreshes), Invitations: len(invitations), Clients: len(clients), Revoked: len(revoked)}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_imports (id, imported, accounts, bindings, tokens, sessions, codes) VALUES (1, $1, $2, $3, $4, $5, $6)`,
		ts(s.now()), n.Accounts, n.Bindings, n.Tokens, n.Sessions, n.Codes); err != nil {
		return ImportCounts{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ImportCounts{}, err
	}
	return n, nil
}
