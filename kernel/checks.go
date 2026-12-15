package kernel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// CheckFields evaluates declared field obligations against supplied work
// fields. Operators: present, equal, matches, and in (every line of the value
// is one of the comma-separated values).
func CheckFields(checks []Check, fields map[string]string) error {
	if fields == nil {
		fields = map[string]string{}
	}
	if errs := diagnoseChecks("", "checks", checks).Errors(); len(errs) > 0 {
		return errs
	}
	var out Diagnostics
	for i, check := range checks {
		location := fmt.Sprintf("checks[%d]", i)
		value, ok := fields[check.Field]
		switch check.Op {
		case "present":
			if !ok || strings.TrimSpace(value) == "" {
				out = append(out, diagnostic("", location, fmt.Sprintf("field %q is required", check.Field), "the station obligation is not satisfied", "provide the field before advancing"))
			}
		case "equal":
			if !ok {
				out = append(out, diagnostic("", location, fmt.Sprintf("field %q must equal %q but is absent", check.Field, check.Value), "the station obligation is not satisfied", "provide the field with the expected value"))
				continue
			}
			if value != check.Value {
				out = append(out, diagnostic("", location, fmt.Sprintf("field %q must equal %q, got %q", check.Field, check.Value, value), "the station obligation is not satisfied", "correct the field value before advancing"))
			}
		case "matches":
			if !ok {
				out = append(out, diagnostic("", location, fmt.Sprintf("field %q must match %q but is absent", check.Field, check.Value), "the station obligation is not satisfied", "provide the field with a matching value"))
				continue
			}
			pattern := regexp.MustCompile(check.Value)
			if !pattern.MatchString(value) {
				out = append(out, diagnostic("", location, fmt.Sprintf("field %q must match %q, got %q", check.Field, check.Value, value), "the station obligation is not satisfied", "correct the field value before advancing"))
			}
		case "in":
			// Every line of the value must be one of the comma-separated values.
			allowed := strings.Split(check.Value, ",")
			for _, v := range strings.Split(value, "\n") {
				if v = strings.TrimSpace(v); v != "" && !slices.Contains(allowed, v) {
					out = append(out, diagnostic("", location, fmt.Sprintf("field %q: %q is not one of %s", check.Field, v, strings.Join(allowed, ", ")), "the station obligation is not satisfied", "use one of the allowed values"))
				}
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	return nil
}
