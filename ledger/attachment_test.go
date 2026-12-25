package ledger_test

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/ledger"
)

func TestAnAttachmentWithANameTypeSizeOrHashThatCannotStandIsRefused(t *testing.T) {
	t.Parallel()
	sound := ledger.Attachment{Name: "the door.png", Type: "image/png", Size: 3, SHA256: strings.Repeat("0a", 32)}
	with := func(change func(*ledger.Attachment)) ledger.Attachment {
		a := sound
		change(&a)
		return a
	}
	for _, a := range []ledger.Attachment{sound,
		with(func(a *ledger.Attachment) { a.Name = strings.Repeat("ü", 127) }),
		with(func(a *ledger.Attachment) { a.Size = 0 }),
		with(func(a *ledger.Attachment) { a.Type = "text/plain; charset=utf-8" }),
	} {
		if err := a.Fault(); err != nil {
			t.Errorf("%+v is refused: %v", a, err)
		}
	}
	names := []string{"", " ", ".", "..", "a/b", `a\b`, "a\nb", "a\x1b[2J", "a\u2028b", "a\xffb", strings.Repeat("ü", 128)}
	for _, name := range names {
		if a := with(func(a *ledger.Attachment) { a.Name = name }); a.Fault() == nil {
			t.Errorf("the name %q is taken", name)
		}
	}
	for _, kind := range []string{"", "png", "/png", "image/", "image/p\nng", strings.Repeat("a", 255) + "/b"} {
		if a := with(func(a *ledger.Attachment) { a.Type = kind }); a.Fault() == nil {
			t.Errorf("the type %q is taken", kind)
		}
	}
	for _, sum := range []string{"", strings.Repeat("0A", 32), strings.Repeat("0a", 31), strings.Repeat("0a", 33), strings.Repeat("0g", 32), strings.Repeat("0a", 32) + "\n"} {
		if a := with(func(a *ledger.Attachment) { a.SHA256 = sum }); a.Fault() == nil {
			t.Errorf("the hash %q is taken", sum)
		}
	}
	if a := with(func(a *ledger.Attachment) { a.Size = -1 }); a.Fault() == nil {
		t.Error("a size below nothing is taken")
	}
	other := with(func(a *ledger.Attachment) { a.Name = "the gate.png" })
	if err := ledger.AttachmentsFault([]ledger.Attachment{sound, other}); err != nil {
		t.Errorf("two that can stand are refused: %v", err)
	}
	if ledger.AttachmentsFault([]ledger.Attachment{sound, other, sound}) == nil || ledger.AttachmentsFault([]ledger.Attachment{sound, {}}) == nil {
		t.Error("two of one name are taken, or one that cannot stand")
	}
}
