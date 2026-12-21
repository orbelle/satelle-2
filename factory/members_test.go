package factory

import (
	"bytes"
	"testing"
)

func TestAC4SplitMembersMatchesTheDecodersMembers(t *testing.T) {
	for _, in := range []string{
		`{}`,
		` { } `,
		`{"a":1}`,
		`{"a":1,"b":"x,}]","c":{"d":[1,{"e":"\"}"}]},"f":null,"g":true,"h":-1.5e3}`,
		"{ \"a\" : [ 1 , 2 ] ,\n\t\"b\" : { \"c\" : \"d\" } }",
		`{"a\"b":1}`,
		`{"é":1}`,
		`{"a":"é\u00e9"}`,
		`{"a":1}x`,
		`[1]`,
		`{"a":}`,
	} {
		want, wantErr := objectMembers([]byte(in))
		got, gotErr := ownedMembers([]byte(in))
		if (wantErr == nil) != (gotErr == nil) {
			t.Fatalf("AC4: %q: the decoder's error %v, the splitter's %v", in, wantErr, gotErr)
		}
		if len(got) != len(want) {
			t.Fatalf("AC4: %q: %d members, the decoder found %d", in, len(got), len(want))
		}
		for i := range want {
			if got[i].name != want[i].name || !bytes.Equal(got[i].key, want[i].key) || !bytes.Equal(got[i].value, want[i].value) {
				t.Fatalf("AC4: %q member %d: %q %s %s, the decoder's %q %s %s", in, i, got[i].name, got[i].key, got[i].value, want[i].name, want[i].key, want[i].value)
			}
		}
	}
}
