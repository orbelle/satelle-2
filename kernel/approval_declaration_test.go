package kernel

import (
	"reflect"
	"testing"
)

func TestAC1NoApprovalBehaviourIsChosenFromItsStationsOtherGates(t *testing.T) {
	if _, ok := reflect.TypeOf(Process{}).MethodByName("ReviewingApproval"); ok {
		t.Fatal("Process.ReviewingApproval chooses an approval gate's behaviour from the other gates at its station")
	}
}
