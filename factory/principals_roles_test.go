package factory

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1KernelBuiltinRolesCoverTheRolesTheFactoryRequires(t *testing.T) {
	for _, role := range append(slices.Clone(OwnerRoles), DriverRole, ProbeRole, IntakeRole, OrchestratorRole) {
		if !slices.Contains(kernel.BuiltinRoles, role) {
			t.Errorf("kernel.BuiltinRoles lacks %q", role)
		}
	}
}
