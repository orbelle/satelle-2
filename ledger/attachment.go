package ledger

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const attachmentLine = 255

var sha256Shape = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Attachment struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func IsSHA256(text string) bool { return sha256Shape.MatchString(text) }

func attachmentText(text string) bool {
	return text != "" && len(text) <= attachmentLine && utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp)
	})
}

func (a Attachment) Fault() error {
	of, kind, slashed := strings.Cut(a.Type, "/")
	switch {
	case !attachmentText(a.Name) || strings.TrimSpace(a.Name) == "" || strings.ContainsAny(a.Name, `/\`) || a.Name == "." || a.Name == "..":
		return fmt.Errorf("%q does not name an attachment: a name is one line of 1 to %d bytes without a slash or a control character", a.Name, attachmentLine)
	case !attachmentText(a.Type) || !slashed || strings.TrimSpace(of) == "" || strings.TrimSpace(kind) == "":
		return fmt.Errorf("the attachment %q has the type %q, and a type is one line such as image/png", a.Name, a.Type)
	case a.Size < 0:
		return fmt.Errorf("the attachment %q has the size %d", a.Name, a.Size)
	case !IsSHA256(a.SHA256):
		return fmt.Errorf("the attachment %q has %q as its SHA-256, and that is 64 lower-case hexadecimal digits", a.Name, a.SHA256)
	}
	return nil
}

func AttachmentsFault(all []Attachment) error {
	for i, a := range all {
		if err := a.Fault(); err != nil {
			return err
		}
		if slices.ContainsFunc(all[:i], func(o Attachment) bool { return o.Name == a.Name }) {
			return fmt.Errorf("two attachments have the name %q", a.Name)
		}
	}
	return nil
}
