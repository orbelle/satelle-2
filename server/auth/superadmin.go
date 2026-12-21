package auth

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

const SuperAdminsSetting = "SATELLE_SERVER_SUPER_ADMINS"

type SuperAdmin struct {
	Principal string
	Email     string
}

func ParseSuperAdmins(raw, ownerEmail, ownerPrincipal string) ([]SuperAdmin, error) {
	var out []SuperAdmin
	for _, entry := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' }) {
		principal, email, named := strings.Cut(entry, "=")
		if !named {
			principal, email = "", entry
		}
		email = strings.TrimSpace(email)
		local, domain, ok := strings.Cut(email, "@")
		if !ok || local == "" || domain == "" || strings.Contains(domain, "@") {
			return nil, fmt.Errorf("%s: %q is not an email address (entries are EMAIL or PRINCIPAL=EMAIL, separated by commas)", SuperAdminsSetting, entry)
		}
		switch {
		case named:
		case strings.EqualFold(email, strings.TrimSpace(ownerEmail)) && strings.TrimSpace(ownerPrincipal) != "":
			principal = strings.TrimSpace(ownerPrincipal)
		default:
			principal = principalOfEmail(local)
		}
		principal = strings.TrimSpace(principal)
		if !principalName.MatchString(principal) {
			return nil, fmt.Errorf("%s: %q does not name a principal; write it as PRINCIPAL=EMAIL", SuperAdminsSetting, entry)
		}
		for _, other := range out {
			switch {
			case other.Principal == principal && !strings.EqualFold(other.Email, email):
				return nil, fmt.Errorf("%s: %s and %s both name principal %q; write one as PRINCIPAL=EMAIL", SuperAdminsSetting, other.Email, email, principal)
			case strings.EqualFold(other.Email, email) && other.Principal != principal:
				return nil, fmt.Errorf("%s: %s names two principals, %q and %q", SuperAdminsSetting, email, other.Principal, principal)
			}
		}
		if !slices.ContainsFunc(out, func(o SuperAdmin) bool { return o.Principal == principal }) {
			out = append(out, SuperAdmin{Principal: principal, Email: email})
		}
	}
	return out, nil
}

func principalOfEmail(local string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(local) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return strings.TrimLeft(b.String(), "._-")
}

// SuperAdminAccount reports whether acct is admin's: its email is
// verified and is the admin's. The sign-in binds only such an account, and
// a factory binds an admin as it loads only to such an account.
func SuperAdminAccount(admin SuperAdmin, acct Account) bool {
	return acct.EmailVerified && strings.EqualFold(strings.TrimSpace(acct.Email), admin.Email)
}

func SuperAdminPrincipals(admins []SuperAdmin) []string {
	out := make([]string, len(admins))
	for i, a := range admins {
		out[i] = a.Principal
	}
	return out
}

// bindSuperAdmin binds a super admin's verified account to its principal
// on the default factory (sto_4226358e) and on each other factory whose
// ledger records the admin's grant (SuperAdminFactories, sto_59ef3821),
// unless the account or the principal is already bound there. A failure on
// another factory is logged; on the default it fails the sign-in.
func (s *SignIn) bindSuperAdmin(acct Account) error {
	if !acct.EmailVerified {
		return nil
	}
	i := slices.IndexFunc(s.SuperAdmins, func(a SuperAdmin) bool { return SuperAdminAccount(a, acct) })
	if i < 0 {
		return nil
	}
	principal := s.SuperAdmins[i].Principal
	if _, bound, err := s.Store.Binding(acct.Key()); err != nil {
		return err
	} else if !bound {
		ok, err := s.Store.BindSuperAdmin(acct.Key(), principal)
		if err != nil {
			return err
		}
		if ok {
			s.logf("super admin bound: principal %q", principal)
		}
	}
	if s.SuperAdminFactories == nil {
		return nil
	}
	for _, id := range s.SuperAdminFactories(principal) {
		ok, err := s.Store.For(id).BindSuperAdmin(acct.Key(), principal)
		switch {
		case err != nil:
			s.logf("super admin binding on factory %s: %v", id, err)
		case ok:
			s.logf("super admin bound: principal %q on factory %s", principal, id)
		}
	}
	return nil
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
