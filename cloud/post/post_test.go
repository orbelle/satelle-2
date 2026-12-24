package post

import "testing"

func TestAnAutomaticAnswerOrAMailingListIsKnownAndAnAlertIsNot(t *testing.T) {
	t.Parallel()
	const answer, list = "it is an automatic answer", "it comes from a mailing list"
	for _, c := range []struct{ name, value, want string }{
		{"auto-submitted", "auto-replied", answer},
		{"auto-submitted", "Auto-Replied; owner-email=\"a@b.example\"", answer},
		{"auto-submitted", "auto-generated", ""},
		{"auto-submitted", "no", ""},
		{"x-autoreply", "yes", answer},
		{"x-autorespond", "away", answer},
		{"return-path", "<>", answer},
		{"return-path", "ann@example.com", ""},
		{"precedence", "auto_reply", answer},
		{"precedence", "bulk", list},
		{"precedence", "List", list},
		{"precedence", "junk", list},
		{"precedence", "first-class", ""},
		{"list-id", "<lamps.example.com>", list},
		{"subject", "auto-replied", ""},
	} {
		if got := (received{Headers: headers{c.name: c.value}}).automatic(); got != c.want {
			t.Errorf("a mail with %s: %s is taken as %q, and not %q", c.name, c.value, got, c.want)
		}
	}
}
