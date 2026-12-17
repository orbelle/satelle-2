package kernel

import (
	"fmt"
	"strings"
)

// Severity distinguishes blocking contradictions from advisory diagnostics.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Diagnostic describes a proved configuration or execution problem.
type Diagnostic struct {
	Severity    Severity
	File        string
	Location    string
	Message     string
	Consequence string
	Suggestion  string
	ErrorIn     string `json:",omitempty"`
}

// Code is the advisory's short name: the word before the first ": " of its
// message ("no-return-path"), or "advisory" when the message has none.
func (d Diagnostic) Code() string {
	if code, _, ok := strings.Cut(d.Message, ": "); ok && code != "" && !strings.ContainsAny(code, " \t") {
		return code
	}
	return "advisory"
}

// Key identifies one advisory at one place, stable across runs: it is what an
// owner accepts (satelle advisory accept KEY).
func (d Diagnostic) Key() string {
	return d.Code() + "@" + d.File + ":" + d.Location
}

func (d Diagnostic) Error() string {
	return d.String()
}

func (d Diagnostic) String() string {
	var b strings.Builder
	location := d.Location
	if location == "" {
		location = "workflow"
	}
	if d.File != "" {
		location = d.File + ":" + location
	}
	if d.Severity != "" {
		fmt.Fprintf(&b, "%s: %s: %s", d.Severity, location, d.Message)
	} else {
		fmt.Fprintf(&b, "%s: %s", location, d.Message)
	}
	if d.Consequence != "" {
		fmt.Fprintf(&b, "; consequence: %s", d.Consequence)
	}
	if d.Suggestion != "" {
		fmt.Fprintf(&b, "; repair: %s", d.Suggestion)
	}
	if d.ErrorIn != "" {
		fmt.Fprintf(&b, "; an error from release %s", d.ErrorIn)
	}
	return b.String()
}

// Diagnostics is an error when it contains blocking diagnostics.
type Diagnostics []Diagnostic

func (d Diagnostics) Error() string {
	switch len(d) {
	case 0:
		return ""
	case 1:
		return d[0].String()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d diagnostics", len(d))
	for _, diag := range d {
		fmt.Fprintf(&b, "\n- %s", diag.String())
	}
	return b.String()
}

func (d Diagnostics) HasErrors() bool {
	for _, diag := range d {
		if diag.Severity == SeverityError {
			return true
		}
	}
	return false
}

func (d Diagnostics) Errors() Diagnostics {
	var out Diagnostics
	for _, diag := range d {
		if diag.Severity == SeverityError {
			out = append(out, diag)
		}
	}
	return out
}

func (d Diagnostics) Warnings() Diagnostics {
	var out Diagnostics
	for _, diag := range d {
		if diag.Severity == SeverityWarning {
			out = append(out, diag)
		}
	}
	return out
}

// Unaccepted splits out the advisories whose key is in accepted: it returns
// the diagnostics still to show and how many advisories were accepted.
func (d Diagnostics) Unaccepted(accepted func(key string) bool) (Diagnostics, int) {
	var out Diagnostics
	n := 0
	for _, diag := range d {
		if diag.Severity == SeverityWarning && accepted != nil && accepted(diag.Key()) {
			n++
			continue
		}
		out = append(out, diag)
	}
	return out, n
}

func diagnostic(file, location, message, consequence, suggestion string) Diagnostic {
	return Diagnostic{
		Severity:    SeverityError,
		File:        file,
		Location:    location,
		Message:     message,
		Consequence: consequence,
		Suggestion:  suggestion,
	}
}

func warning(file, location, message, consequence, suggestion string) Diagnostic {
	d := diagnostic(file, location, message, consequence, suggestion)
	d.Severity = SeverityWarning
	return d
}
