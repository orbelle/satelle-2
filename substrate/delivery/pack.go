// Package delivery supplies optional reference declarations, never host grants.
package delivery

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/orbelle/satelle/v2/kernel"
)

//go:embed workflow.json
var declaration []byte

// Example returns a private copy which the caller can customise.
func Example() kernel.Flow {
	var flow kernel.Flow
	if err := json.Unmarshal(declaration, &flow); err != nil {
		panic(err) // invalid bundled asset, not user input
	}
	return flow
}

var loadReference = sync.OnceValue(Example)

// Validate checks only this pack's mandatory operations. A factory can
// change station names, roles and checks without bypassing a delivery gate.
func Validate(flow kernel.Flow) error {
	if err := kernel.Validate("config.Flow", flow); err != nil {
		return err
	}
	reference := loadReference()
	at := flow.Start
	for expected := reference.Start; expected != ""; expected = reference.Stations[expected].Next {
		want := reference.Stations[expected]
		st := flow.Stations[at]
		if st.Action != want.Action {
			return fmt.Errorf("config.Flow.Stations[%q].Action: expected %q; repair the normal route to preserve every delivery gate", at, want.Action)
		}
		if want.Next == "" {
			if st.Next != "" {
				return fmt.Errorf("config.Flow.Stations[%q].Next: done must be terminal", at)
			}
			break
		}
		if st.Role == "" {
			return fmt.Errorf("config.Flow.Stations[%q].Role: %s requires an explicitly authorised role", at, st.Action)
		}
		failure, err := kernel.NextStation("config.Flow", flow, at, kernel.RouteFailure)
		if err != nil {
			return err
		}
		hold := flow.Stations[failure]
		if hold.Action != reference.Stations[want.Failure].Action && !(hold.Action == "" && hold.Next == "" && hold.Role == "") {
			return fmt.Errorf("config.Flow.Stations[%q].Failure: must enter a hold", at)
		}
		at, err = kernel.NextStation("config.Flow", flow, at, kernel.RouteNormal)
		if err != nil {
			return err
		}
	}
	return nil
}
