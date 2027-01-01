package factory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type AskedAgain struct {
	Source, Link string

	Attachments []ledger.Attachment `json:",omitempty"`
}

type connected struct{ Did, What string }

type keyed struct {
	Did, What string

	Machine string    `json:",omitempty"`
	Made    time.Time `json:",omitzero"`
	Reason  string    `json:",omitempty"`
}

type NotDone struct {
	What   string
	About  string
	To     string `json:",omitempty"`
	At     string `json:",omitempty"`
	Answer string `json:",omitempty"`
	Asked  string `json:",omitempty"`
	Title  string `json:",omitempty"`
	Reason string
	For    uint64    `json:",omitempty"`
	Sent   time.Time `json:",omitzero"`
	BackBy string    `json:",omitempty"`
	BackAt time.Time `json:",omitzero"`
	Full   bool      `json:",omitempty"`
}

func (f *Factory) Obey(ctx context.Context, acts []cloud.Act) (faults error) {
	for _, a := range acts {
		if err := f.obeyOne(ctx, a); !errors.Is(err, engine.ErrDone) {
			faults = errors.Join(faults, err)
		}
	}
	return faults
}

func (f *Factory) obeyOne(ctx context.Context, a cloud.Act) error {
	if a.What == cloud.ActMember {
		return f.Book.Member(a.To, staff.Membership{Who: Veil(a.About), Role: a.At, Was: a.Reason, Maker: a.Maker, Service: a.Service, Reader: a.Reader}, engine.Actor{Name: a.By, Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID})
	}
	if op, ok := mailNotes[a.To]; ok && a.What == cloud.ActMail {
		return f.Book.Note(op, "", struct{}{}, engine.Actor{Name: a.By, Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID})
	}
	if a.What == cloud.ActMachine {
		h, _ := cloud.Recorded(a.At)
		return f.Book.Note(engine.OpRemoved, "", engine.Removal{Worker: h.Worker(), Host: Veil(a.At), At: a.Made}, engine.Actor{Name: a.By, Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID})
	}
	if a.What == cloud.ActKey {
		said := keyed{Did: Veil(a.To), What: Veil(a.At)}
		if k := a.Key; k != nil {
			machine := Veil(k.Machine)
			said = keyed{Did: "made", What: Veil(k.Name), Machine: machine, Made: k.Made, Reason: "made " + k.Made.UTC().Format(time.DateTime) + " UTC by the machine " + machine + ", and nobody confirmed it"}
		}
		return f.Book.Note(cloud.OpKey, "", said, engine.Actor{Name: a.By, Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID})
	}
	var by engine.Actor
	var named bool
	person := cmp.Or(a.Person, a.By)
	f.Book.View(func(applied engine.Applied, _ engine.State) { by, named = applied.PersonOf(person, a.Maker) })
	if a.Person != "" {
		by = engine.Client(a.By, person)
		by.Maker = a.Maker
	}
	if a.What == cloud.ActCarried || a.What == cloud.ActMail && a.To == cloud.MailAnswers || a.What == cloud.ActLetter || a.What == cloud.ActIssue {
		by, named = Satelle, true
	}
	by.Place, by.Act = cloud.Web, a.ID
	op, err := cloud.OpTakenBack, error(engine.Refusal(cmp.Or(a.BackBy, a.By)+" took it back"))
	switch {
	case a.Back:
	case !named:
		op, err = cloud.OpRefused, engine.Refusal(person+" is not one of the people of this factory")
	default:
		op, err = cloud.OpRefused, f.act(ctx, a, by)
	}
	var refused engine.Refusal
	if !errors.As(err, &refused) {
		return err
	}
	about := a.About
	if _, err := f.Item(about); err != nil {
		about = ""
	}
	title := ""
	if a.Story != nil {
		title = Veil(a.Story.Title)
		if a.What == cloud.ActRequest {
			title = cloud.Story(Story(*a.Story).veiled()).Named()
		}
	}
	said := NotDone{What: a.What, About: Veil(a.About), To: Veil(a.To), At: Veil(a.At), Answer: Veil(a.Answer), Asked: Veil(a.Reason), Title: title, Reason: Veil(refused.Error()), Full: errors.As(err, new(engine.Crowded))}
	if a.Back && a.What == cloud.ActReply {
		said.For, said.Sent, said.BackBy, said.BackAt = a.For, a.Made, cmp.Or(a.BackBy, a.By), a.BackAt
	}
	return f.Book.Note(op, about, said, by)
}

func (f *Factory) act(ctx context.Context, a cloud.Act, by engine.Actor) error {
	switch a.What {
	case cloud.ActMove:
		return f.Book.MoveSince(a.About, a.For, a.To, a.At, Veil(a.Reason), by)
	case cloud.ActAnswer:
		var asked []engine.Attempt
		var left error = engine.Refusal("there is no item " + a.About)
		f.Book.View(func(_ engine.Applied, state engine.State) {
			if it := state.Items[a.About]; it != nil {
				asked, left = slices.Collect(maps.Values(it.Open)), cmp.Or(it.AnsweredFirst("", a.For), it.Left())
			}
		})
		i := slices.IndexFunc(asked, func(open engine.Attempt) bool { return open.Event() == a.For })
		if i < 0 {
			return left
		}
		r := asked[i].Answer(verdict(a.Answer == cloud.Yes), Veil(a.Reason))
		r.Attachments = veiledAttachments(a.Attachments)
		return f.Book.Finish(r, by)
	case cloud.ActReply:
		return f.Book.ReplyWith(a.For, a.Answer, Veil(a.Reason), veiledAttachments(a.Attachments), by)
	case cloud.ActTakeBack:
		if a.To != "" {
			_, answer, made, err := f.Book.Made(a.To)
			if err == nil && !made {
				err = fmt.Errorf("%s takes back %s, which is not in the ledger yet", a.ID, a.To)
			}
			if err != nil {
				return err
			}
			a.For = answer
		}
		if !f.holds(a.About, a.For) {
			return engine.Refusal(fmt.Sprintf("%s has no answer %d", a.About, a.For))
		}
		_, err := f.TakeBackAnswer(a.For, a.Reason, by)
		return err
	case cloud.ActStart:
		_, err := f.Start(a.About, by)
		return err
	case cloud.ActHold:
		return f.Hold(a.About, "", time.Time{}, a.Reason, by)
	case cloud.ActUnhold:
		return f.Unhold(a.About, a.Reason, by)
	case cloud.ActContributor:
		return f.Book.Contributor(a.About, a.At, a.To == cloud.ContributorOut, by)
	case cloud.ActSetting:
		var changes []engine.RunningChange
		for _, s := range a.Settings {
			changes = append(changes, engine.RunningChange{Key: s.Key, To: s.To})
		}
		return f.Set(ctx, changes, a.At, a.Reason, by)
	case cloud.ActSchedule:
		return f.actOnSchedule(a, by)
	case cloud.ActNew, cloud.ActChange:
		return f.word(ctx, a, by)
	case cloud.ActRequest, cloud.ActIssue:
		return f.takeRequest(a, by)
	case cloud.ActAlert:
		return f.takeAlert(a, by)
	case cloud.ActTalk, cloud.ActWording, cloud.ActRaise:
		return f.talkOnThePage(a, by)
	case cloud.ActHandIn:
		if a.Code == nil {
			return engine.Refusal("this act names no commit")
		}
		return f.HandIn(ctx, a.About, *a.Code, by)
	case cloud.ActTake:
		var words cloud.Story
		if a.Story != nil {
			words = *a.Story
		}
		_, err := f.Take(a.Items, words.Title, words.Text, a.Reason, by)
		return err
	case cloud.ActDecline:
		return f.Decline(a.About, a.Reason, by)
	case cloud.ActMessage:
		_, err := f.WriteMessage(a.About, a.Reason, by)
		return err
	case cloud.ActTell:
		_, err := f.Book.TellWith(a.About, Veil(a.Reason), veiledAttachments(a.Attachments), by)
		return err
	case cloud.ActDetach:
		return f.detach(a, by)
	case cloud.ActMail:
		return f.takeMail(ctx, a, by)
	case cloud.ActLetter:
		return f.takeLetter(a, by)
	case cloud.ActHeard:
		return f.hear(ctx, a, by)
	case cloud.ActCarried:
		return f.Book.MessageCarried(a.For, a.At, Veil(a.Reason), by)
	case cloud.ActSlack:
		return f.Book.Act(engine.RightManage, cloud.OpSlack, "", connected{Veil(a.To), Veil(a.At)}, by)
	case cloud.ActGitHub:
		return f.Book.Act(engine.RightManage, cloud.OpGitHub, "", connected{Veil(a.To), Veil(a.At)}, by)
	}
	return engine.Refusal("this version does not know the act " + a.What)
}

func (f *Factory) hear(ctx context.Context, a cloud.Act, person engine.Actor) error {
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	by := Satelle
	by.Place, by.Act = person.Place, person.Act
	return f.Book.Hear(a.About, VeiledMessage(engine.Message{To: c.Name, Way: a.To, WayID: a.At, Text: a.Reason}), person, by)
}

func (f *Factory) takeRequest(a cloud.Act, by engine.Actor) error {
	if a.Story == nil {
		return engine.Refusal("this act holds no request")
	}
	attachments := veiledAttachments(a.Attachments)
	id, before, err := f.MakeRequest(Story(*a.Story), a.Code, a.Process, by, func(id string, c engine.Created, by engine.Actor) (string, uint64, error) {
		c.Attachments = attachments
		return f.Book.Request(id, c, by)
	})
	if err != nil || before == 0 {
		return err
	}
	s := Story(*a.Story).veiled()
	return f.Book.Act(engine.RightAsk, cloud.OpAskedAgain, id, AskedAgain{s.Source, s.Link, attachments}, by)
}

func (f *Factory) takeAlert(a cloud.Act, by engine.Actor) error {
	if a.Story == nil || a.Alert == nil {
		return engine.Refusal("this act holds no alert")
	}
	s := Story(*a.Story).veiled()
	return f.Book.Alert(a.Alert.Fresh, engine.Alert{Title: s.Title, Text: s.Text, Link: s.Link, Mark: Veil(a.Alert.Mark),
		Resolved: a.Alert.Kind == cloud.KindResolved, Question: a.Alert.Kind == cloud.KindQuestion, Notice: a.Alert.Notice, Count: a.Alert.Count}, by)
}

func (f *Factory) word(ctx context.Context, a cloud.Act, by engine.Actor) error {
	if a.Story == nil {
		return engine.Refusal("this act holds no story")
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	story, err := Story(*a.Story).Judged(c)
	if err != nil {
		return err
	}
	if a.What == cloud.ActChange {
		return f.Book.RewordSince(a.About, a.For, story, by)
	}
	id, err := f.NewID("sto")
	if err != nil {
		return err
	}
	return f.Book.Create(id, story, by)
}
