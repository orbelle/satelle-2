package cloud_test

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
)

func TestARecordIsRefusedForItsSizeOrAFieldThatItDoesNotHave(t *testing.T) {
	t.Parallel()
	const at = `"2026-12-29T10:00:00Z"`
	whole := `{"id":"one","program":"quill","started":` + at + `,"last":` + at + `,"ended":` + at + `,"named":["sto_1"],"changes":[{"kind":"push","count":2,"last":` + at + `}],"log":"","fingerprint":"ab","until":` + at + `}`
	sized := func(size int) string {
		return strings.Replace(whole, `"log":""`, `"log":"`+strings.Repeat("x", size-len(whole))+`"`, 1)
	}
	with := func(old, next string) string {
		if !strings.Contains(whole, old) {
			t.Fatalf("the record has no %s", old)
		}
		return strings.Replace(whole, old, next, 1)
	}
	for name, raw := range map[string]string{"of every field": whole, "of 2048 bytes": sized(2048), "that has not ended": with(`"ended":`+at+`,`, "")} {
		if s, err := cloud.ReadSession([]byte(raw)); err != nil || s.ID != "one" || s.Unnamed() {
			t.Errorf("a record %s is read as %+v: %v", name, s, err)
		}
	}
	const secret = "swordfish"
	for name, c := range map[string]struct{ raw, id string }{
		"of 2049 bytes":                  {sized(2049), "one"},
		"with an unknown field":          {with(`"log"`, `"prompt":"`+secret+`","log"`), "one"},
		"with an unknown field inside":   {with(`"count"`, `"`+secret+`":1,"count"`), "one"},
		"that names its machine":         {with(`"log"`, `"machine":"`+secret+`","log"`), "one"},
		"with a field of another type":   {with(`"named":["sto_1"]`, `"named":"`+secret+`"`), "one"},
		"without an ID":                  {with(`"id":"one",`, ""), ""},
		"with an ID that is too long":    {with(`"one"`, `"`+strings.Repeat("é", 201)+`"`), ""},
		"without a program":              {with(`"program":"quill",`, ""), "one"},
		"without its start":              {with(`"started":`+at+`,`, ""), "one"},
		"without its last act":           {with(`"last":`+at+`,`, ""), "one"},
		"without the time of its end":    {with(`,"until":`+at, ""), "one"},
		"with a change without a kind":   {with(`"kind":"push",`, ""), "one"},
		"with a change without a number": {with(`"count":2,`, ""), "one"},
		"with a change without a time":   {with(`"count":2,"last":`+at, `"count":2`), "one"},
		"that is no object":              {`"` + secret + `"`, ""},
		"that is nothing":                {"null", ""},
	} {
		if s, err := cloud.ReadSession([]byte(c.raw)); err == nil || s.ID != c.id || strings.Contains(err.Error(), secret) {
			t.Errorf("a record %s is read as %+v, and the reason is %v", name, s, err)
		}
	}
}
