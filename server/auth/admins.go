package auth

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Admin is a super admin the server registers from its environment at
// start (sto_59ef3821 AC3, as v1's SATELLE_SERVER_ADMIN_EMAILS and
// SATELLE_SERVER_ADMIN_SUBJECTS): an identity, by verified email or by
// subject at the server's provider, that holds role owner on every factory
// the server serves, as Principal.
type Admin struct {
	Principal string
	Email     string
	Subject   string
}

var adminName = regexp.MustCompile(`[^a-z0-9._-]+`)

// ParseAdmins reads the super-admin settings: comma-separated entries,
// each an identity or principal=identity. A bare email's principal is its
// local part (lower case, other characters as "-"); a bare subject's is
// the subject so cleaned.
func ParseAdmins(emails, subjects string) ([]Admin, error) {
	var out []Admin
	add := func(entry string, email bool) error {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil
		}
		principal, id, named := strings.Cut(entry, "=")
		if !named {
			id = entry
			principal = id
			if email {
				principal, _, _ = strings.Cut(id, "@")
			}
			principal = strings.Trim(adminName.ReplaceAllString(strings.ToLower(principal), "-"), "-._")
		}
		principal, id = strings.TrimSpace(principal), strings.TrimSpace(id)
		switch {
		case principal == "" || id == "":
			return fmt.Errorf("super admin %q: want an identity or principal=identity", entry)
		case email && !strings.Contains(id, "@"):
			return fmt.Errorf("super admin %q: not an email address", entry)
		}
		a := Admin{Principal: principal}
		if email {
			a.Email = id
		} else {
			a.Subject = id
		}
		out = append(out, a)
		return nil
	}
	var errs []error
	for e := range strings.SplitSeq(emails, ",") {
		errs = append(errs, add(e, true))
	}
	for e := range strings.SplitSeq(subjects, ",") {
		errs = append(errs, add(e, false))
	}
	return out, errors.Join(errs...)
}

// AdminPrincipals are the principals of admins, each once.
func AdminPrincipals(admins []Admin) []string {
	var out []string
	for _, a := range admins {
		if !slices.Contains(out, a.Principal) {
			out = append(out, a.Principal)
		}
	}
	return out
}

// AdminAccount reports whether account (an account key) is the account of
// a super admin named principal: by its subject at the server's provider.
// An admin named by email is known by its account only at sign-in.
func AdminAccount(admins []Admin, principal, namespace, account string) bool {
	for _, a := range admins {
		if a.Principal == principal && a.Subject != "" && AccountKey(namespace, a.Subject) == account {
			return true
		}
	}
	return false
}

// adminOf is the super admin account acct is, by its verified email or its
// subject in the server's namespace.
func (s *SignIn) adminOf(acct Account) (Admin, bool) {
	for _, a := range s.Admins {
		switch {
		case a.Email != "" && acct.EmailVerified && strings.EqualFold(a.Email, acct.Email):
			return a, true
		case a.Subject != "" && acct.Namespace == s.Namespace && a.Subject == acct.Subject:
			return a, true
		}
	}
	return Admin{}, false
}

// bindAdmin binds a super admin's account to its principal in each
// factory whose ledger lists the admin (AdminFactories), unless the
// principal or the account is already bound there.
func (s *SignIn) bindAdmin(acct Account) error {
	a, ok := s.adminOf(acct)
	if !ok || s.AdminFactories == nil {
		return nil
	}
	var errs []error
	for _, id := range s.AdminFactories(a.Principal) {
		view := s.Store
		if id != s.Store.Factory() {
			view = s.Store.For(id)
		}
		bound, err := view.BindAdmin(acct.Key(), a.Principal)
		if err != nil {
			errs = append(errs, err)
		} else if bound {
			s.logf("super admin bound: principal %q on factory %s", a.Principal, cmp.Or(id, "default"))
		}
	}
	return errors.Join(errs...)
}

// BindAdmin binds account to principal in this view's factory unless the
// account or the principal is already bound there; it reports whether it
// bound.
func (s *Store) BindAdmin(account, principal string) (bool, error) {
	if !validKey(account) || principal == "" {
		return false, errors.New("binding needs an account and a principal")
	}
	return s.b.bindAdmin(Binding{Factory: s.factory, Account: account, Principal: principal, Created: s.now().UTC()})
}

func (p *pg) bindAdmin(b Binding) (bool, error) {
	ctx, cancel := p.ctx()
	defer cancel()
	tag, err := p.pool.Exec(ctx, `INSERT INTO auth_bindings (factory, account, principal, owner, created)
		SELECT $1, $2, $3, false, $4
		WHERE NOT EXISTS (SELECT 1 FROM auth_bindings WHERE factory = $1 AND (account = $2 OR principal = $3))
		ON CONFLICT DO NOTHING`, b.Factory, b.Account, b.Principal, ts(b.Created))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (f *files) bindAdmin(b Binding) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.allBindings()
	if err != nil {
		return false, err
	}
	for _, o := range all {
		if o.Account == b.Account || o.Principal == b.Principal {
			return false, nil
		}
	}
	return true, f.write(filepath.Join(f.dir, "bindings", b.Account+".json"), b)
}
