package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

type doctorFacts struct {
	Repo, Dir, Project string
	State              *factory.State
	Policy             *policy.Policy
}

type doctorCheck struct {
	Name string
	Run  func(w io.Writer, r doctorFacts) error
}

var doctorChecks []doctorCheck

func registerDoctorCheck(c doctorCheck) bool {
	if c.Name == "" || c.Run == nil {
		panic("doctor: a check is registered with a name and a Run")
	}
	if slices.ContainsFunc(doctorChecks, func(o doctorCheck) bool { return o.Name == c.Name }) {
		panic(fmt.Sprintf("doctor: check %s is registered twice", c.Name))
	}
	doctorChecks = append(doctorChecks, c)
	slices.SortFunc(doctorChecks, func(a, b doctorCheck) int { return strings.Compare(a.Name, b.Name) })
	return true
}

func runDoctorChecks(w io.Writer, r doctorFacts) error {
	var errs []error
	for _, c := range doctorChecks {
		if err := c.Run(w, r); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.Name, err))
		}
	}
	return errors.Join(errs...)
}
