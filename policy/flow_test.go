package policy

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/kernel"
)

// flowPolicy validates a satelle.toml with the given [flow] text (none when
// empty) and returns the loaded policy and every diagnostic or error.
func flowPolicy(t *testing.T, flow string) (*Policy, kernel.Diagnostics, error) {
	t.Helper()
	text := "name = 'press'\n[members.self]\norigin = 'remote'\n" + flow
	p, err := LoadFS(fstest.MapFS{"satelle.toml": {Data: []byte(text)}})
	if err != nil {
		return nil, nil, err
	}
	ds := p.Diagnose(nil)
	if errs := ds.Errors(); len(errs) > 0 {
		return p, ds, errs[0]
	}
	return p, ds, nil
}

// AC1: a positive integer open_limit is valid and read as the limit.
func TestFlowOpenLimitPositiveIsValid(t *testing.T) {
	p, _, err := flowPolicy(t, "[flow]\nopen_limit = 50\n")
	if err != nil || p.OpenLimit() != 50 {
		t.Fatalf("open_limit = 50: limit %d, %v", p.OpenLimit(), err)
	}
}

// AC1: a policy with no [flow] table is valid and has no limit; nor does an
// empty [flow] table. This also asserts the kernel holds no default (AC6).
func TestFlowNoTableHasNoLimit(t *testing.T) {
	for _, flow := range []string{"", "[flow]\n"} {
		p, _, err := flowPolicy(t, flow)
		if err != nil || p.OpenLimit() != 0 {
			t.Fatalf("%q: limit %d, %v", flow, p.OpenLimit(), err)
		}
	}
}

// AC1: zero, negative and non-integer values are errors naming the key.
func TestFlowOpenLimitInvalidNamesKey(t *testing.T) {
	for _, flow := range []string{
		"[flow]\nopen_limit = 0\n",
		"[flow]\nopen_limit = -3\n",
		"[flow]\nopen_limit = 2.5\n",
		"[flow]\nopen_limit = '50'\n",
		"[flow]\nopen_limit = true\n",
		"[flow]\nopen_limit = [50]\n",
	} {
		_, _, err := flowPolicy(t, flow)
		var d kernel.Diagnostic
		if !errors.As(err, &d) {
			t.Fatalf("%q: want a diagnostic, got %v", flow, err)
		}
		if d.File != ".satelle/satelle.toml" || !strings.Contains(d.Location, "open_limit") {
			t.Fatalf("%q: diagnostic does not name flow.open_limit: %+v", flow, d)
		}
	}
}

// AC1: an unknown key in [flow] is refused, so a misspelt limit cannot
// silently become no limit.
func TestFlowUnknownKeyRefused(t *testing.T) {
	_, _, err := flowPolicy(t, "[flow]\nopen_limt = 50\n")
	var d kernel.Diagnostic
	if !errors.As(err, &d) || !strings.Contains(d.Location, "open_limt") {
		t.Fatalf("misspelt key: %v", err)
	}
}
