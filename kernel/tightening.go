package kernel

import (
	"fmt"
	"strconv"
	"strings"
)

type Tightening struct {
	Code       string
	Introduced string
	ErrorIn    string
}

var AmbiguousSelection = Tightening{Code: "ambiguous-selection", Introduced: "2.3.0", ErrorIn: "2.4.0"}

var Tightenings = []Tightening{AmbiguousSelection}

func (t Tightening) diagnostic(file, location, message, consequence, suggestion string) Diagnostic {
	d := warning(file, location, t.Code+": "+message, consequence, suggestion)
	d.ErrorIn = t.ErrorIn
	return d
}

func (t Tightening) Check(release string) error {
	introduced, err := ParseRelease(t.Introduced)
	if err != nil {
		return fmt.Errorf("tightening %s: introduced: %w", t.Code, err)
	}
	errorIn, err := ParseRelease(t.ErrorIn)
	if err != nil {
		return fmt.Errorf("tightening %s: error in: %w", t.Code, err)
	}
	current, err := ParseRelease(release)
	if err != nil {
		return fmt.Errorf("release %q: %w", release, err)
	}
	switch {
	case CompareRelease(errorIn, introduced) <= 0:
		return fmt.Errorf("tightening %s becomes an error in %s, not after the release %s that introduced it", t.Code, t.ErrorIn, t.Introduced)
	case CompareRelease(current, errorIn) >= 0:
		return fmt.Errorf("tightening %s was due to become an error in %s and the release is %s: make its rule an error, with the fixtures of %s that it rejects migrated", t.Code, t.ErrorIn, release, t.Introduced)
	}
	return nil
}

func ParseRelease(v string) ([3]int, error) {
	var out [3]int
	core, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(v), "v"), "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, fmt.Errorf("%q is not a release MAJOR.MINOR.PATCH", v)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, fmt.Errorf("%q is not a release MAJOR.MINOR.PATCH", v)
		}
		out[i] = n
	}
	return out, nil
}

func CompareRelease(a, b [3]int) int {
	for i := range a {
		switch {
		case a[i] < b[i]:
			return -1
		case a[i] > b[i]:
			return 1
		}
	}
	return 0
}
