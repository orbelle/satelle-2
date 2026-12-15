package kernel

import (
	"fmt"
	"slices"
	"strings"
)

// GuardTool evaluates only the declared station's grant. The host must
// independently establish the actor, current station and live assignment.
func GuardTool(auth Authority, actor string, station Station, tool string) error {
	if err := Require(auth, actor, station.Role); err != nil {
		return err
	}
	if strings.TrimSpace(tool) == "" || !slices.Contains(station.Tools, tool) {
		return fmt.Errorf("tool %q is not declared for this station", tool)
	}
	return nil
}

// Require verifies that an actor has a declared authority role.
func Require(auth Authority, actor, role string) error {
	if actor == "" {
		return diagnostic("", "authority.actor", "actor is empty", "the action cannot be attributed to an authority principal", "supply the authenticated actor name")
	}
	if role == "" {
		return diagnostic("", "authority.role", "role is empty", "the action has no enforceable authority requirement", "supply a declared role")
	}
	principal, ok := auth[actor]
	if !ok {
		return diagnostic("", fmt.Sprintf("authority[%q]", actor), fmt.Sprintf("actor %q is not declared", actor), "unknown actors cannot exercise workflow authority", "add the actor to authority or use a declared actor")
	}
	if !knownRole(auth, role) {
		return diagnostic("", "authority.role", fmt.Sprintf("role %q is not declared by any principal", role), "unknown roles cannot be required at execution", "grant the role to an authorised principal or correct the workflow role")
	}
	if !hasRole(principal, role) {
		return diagnostic("", fmt.Sprintf("authority[%q].roles", actor), fmt.Sprintf("actor %q does not have role %q", actor, role), "the actor cannot perform this action", "use an actor with the required role or change authority explicitly")
	}
	return nil
}

func knownRole(auth Authority, role string) bool {
	for _, principal := range auth {
		if hasRole(principal, role) {
			return true
		}
	}
	return false
}

func hasRole(principal Principal, role string) bool {
	for _, candidate := range principal.Roles {
		if candidate == role {
			return true
		}
	}
	return false
}
