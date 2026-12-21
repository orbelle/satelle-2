package auth

import (
	"fmt"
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

func SuperAdminPrincipals(admins []SuperAdmin) []string {
	out := make([]string, len(admins))
	for i, a := range admins {
		out[i] = a.Principal
	}
	return out
}

func (s *SignIn) bindSuperAdmin(acct Account) error {
	if !acct.EmailVerified {
		return nil
	}
	i := slices.IndexFunc(s.SuperAdmins, func(a SuperAdmin) bool { return strings.EqualFold(strings.TrimSpace(acct.Email), a.Email) })
	if i < 0 {
		return nil
	}
	if _, bound, err := s.Store.Binding(acct.Key()); err != nil || bound {
		return err
	}
	principal := s.SuperAdmins[i].Principal
	bound, err := s.Store.BindSuperAdmin(acct.Key(), principal)
	if err == nil && bound {
		s.logf("super admin bound: principal %q", principal)
	}
	return err
}
