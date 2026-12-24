package host

import (
	"context"
	"fmt"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

var mailNotes = map[string]string{cloud.MailOn: "mail.on", cloud.MailOff: "mail.off", cloud.MailDropped: "mail.discarded"}

func (f *Factory) takeMail(ctx context.Context, a cloud.Act, by engine.Actor) error {
	if a.Story == nil {
		return engine.Refusal("this act holds no mail")
	}
	switch a.To {
	case cloud.MailAsks:
		return f.takeRequest(a, by)
	case cloud.MailLetIn:
		_, _, err := f.request(Story(*a.Story), nil, false, by, f.Book.LetIn)
		return err
	case cloud.MailAnswers:
		item := a.About
		if item == "" {
			of, _, made, err := f.Book.Made(a.Answer)
			switch {
			case err != nil:
				return err
			case !made:
				return fmt.Errorf("%s answers the mail of %s, which is not in the ledger yet", a.ID, a.Answer)
			case of == "":
				return engine.Refusal("the first mail of this exchange was refused")
			}
			item = of
		}
		_, err := f.ReceiveMessage(ctx, item, engine.Message{From: a.By, Way: cloud.Mail, WayID: a.At, Text: a.Story.Text}, by)
		return err
	}
	return engine.Refusal("this version does not know the mail " + a.To)
}
