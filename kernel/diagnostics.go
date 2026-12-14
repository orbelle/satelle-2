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
