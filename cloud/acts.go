package cloud

import (
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	ActMove        = "move"
	ActAnswer      = "answer"
	ActReply       = "reply"
	ActTakeBack    = "take-back"
	ActStart       = "start"
	ActNew         = "new"
	ActRequest     = "request"
	ActChange      = "change"
	ActSchedule    = "schedule"
	ActSetting     = "setting"
	ActMember      = "member"
	ActHold        = "hold"
	ActUnhold      = "unhold"
	ActMessage     = "message"
	ActTell        = "tell"
	ActContributor = "contributor"
	ActAlert       = "alert"
	ActTalk        = "talk"
	ActWording     = "wording"
	ActRaise       = "raise"
	ActHandIn      = "hand-in"
	ActMail        = "mail"
	ActTake        = "take"
	ActDecline     = "decline"
	ActLetter      = "letter"
	ActHeard       = "heard"
	ActCarried     = "carried"
	ActSlack       = "slack"
	ActGitHub      = "github"
	ActMachine     = "machine"
	ActKey         = "key"
	ActIssue       = "issue"
	ActDetach      = "detach"
	ActWord        = "word"
)

const (
	TraitClient      = "client"
	TraitService     = "service"
	TraitReader      = "reader"
	TraitQuestion    = "question"
	TraitAttachments = "attachments"
)

type Kind struct {
	Name   string
	Own    bool
	Holds  func(Act) bool
	Files  bool
	Code   bool
	Flag   func(*Beat) *bool
	Before bool
}

type Trait struct {
	Name string
	Flag func(*Beat) *bool
}

func services(b *Beat) *bool { return &b.Services }

func slackFlag(b *Beat) *bool { return &b.Slack }

func answerAttachments(b *Beat) *bool { return &b.AnswerAttachments }

var Kinds = []Kind{
	{Name: ActMove, Own: true, Before: true, Holds: func(a Act) bool { return a.About != "" && a.For != 0 && a.To != "" }},
	{Name: ActAnswer, Own: true, Before: true, Files: true, Holds: func(a Act) bool {
		return a.About != "" && a.For != 0 && (a.Answer == Yes || a.Answer == No)
	}},
	{Name: ActReply, Own: true, Before: true, Files: true, Holds: func(a Act) bool { return a.About != "" && a.For != 0 && a.Answer != "" }},
	{Name: ActTakeBack, Own: true, Before: true, Holds: func(a Act) bool { return a.About != "" && a.For != 0 }},
	{Name: ActStart, Own: true, Before: true, Holds: isAbout},
	{Name: ActNew, Own: true, Before: true, Holds: func(a Act) bool { return a.About == "" && a.For == 0 && a.Story != nil }},
	{Name: ActRequest, Own: true, Before: true, Files: true, Code: true, Holds: func(a Act) bool {
		return a.About == "" && a.For == 0 && a.Story != nil && a.Story.Asks()
	}},
	{Name: ActChange, Own: true, Before: true, Holds: func(a Act) bool { return a.About != "" && a.For != 0 && a.Story != nil }},
	{Name: ActSchedule, Own: true, Before: true, Holds: func(a Act) bool {
		return a.About != "" && slices.Contains([]string{ScheduleStart, ScheduleHold, ScheduleUnhold}, a.To) && (a.To != ScheduleHold || a.Reason != "")
	}},
	{Name: ActSetting, Own: true, Before: true, Holds: func(a Act) bool {
		return says(a) && len(a.Settings) != 0 && !slices.ContainsFunc(a.Settings, func(s Setting) bool { return s.Key == "" })
	}},
	{Name: ActMember, Flag: func(b *Beat) *bool { return &b.Members }},
	{Name: ActHold, Own: true, Before: true, Holds: func(a Act) bool { return a.About != "" && a.Reason != "" }},
	{Name: ActUnhold, Own: true, Before: true, Holds: isAbout},
	{Name: ActMessage, Own: true, Before: true, Holds: says},
	{Name: ActTell, Own: true, Before: true, Files: true, Holds: says},
	{Name: ActContributor, Own: true, Before: true, Holds: func(a Act) bool {
		return a.About != "" && a.At != "" && (a.To == ContributorAdd || a.To == ContributorOut)
	}},
	{Name: ActAlert, Flag: services},
	{Name: ActTalk, Own: true, Before: true, Holds: says},
	{Name: ActWording, Own: true, Before: true, Holds: func(a Act) bool {
		return a.About != "" && a.To != "" && a.For != 0 && a.Story != nil && strings.TrimSpace(a.Story.Title) != ""
	}},
	{Name: ActRaise, Own: true, Before: true, Holds: func(a Act) bool { return a.About != "" && a.To != "" && a.For != 0 }},
	{Name: ActHandIn, Own: true, Before: true, Code: true, Holds: func(a Act) bool { return a.About != "" && a.Story == nil && a.Code != nil }},
	{Name: ActMail, Flag: func(b *Beat) *bool { return &b.Mail }},
	{Name: ActTake, Own: true, Before: true, Holds: func(a Act) bool {
		return a.About == AboutProcess && len(a.Items) != 0 && !slices.Contains(a.Items, "")
	}},
	{Name: ActDecline, Own: true, Before: true, Holds: says},
	{Name: ActLetter, Flag: func(b *Beat) *bool { return &b.Letters }},
	{Name: ActHeard, Flag: slackFlag},
	{Name: ActCarried, Flag: slackFlag},
	{Name: ActSlack, Flag: slackFlag},
	{Name: ActGitHub, Flag: func(b *Beat) *bool { return &b.GitHub }},
	{Name: ActMachine, Flag: func(b *Beat) *bool { return &b.Machines }},
	{Name: ActKey, Flag: func(b *Beat) *bool { return &b.Keys }},
	{Name: ActIssue, Flag: func(b *Beat) *bool { return &b.Issues }},
	{Name: ActDetach, Flag: answerAttachments, Holds: func(a Act) bool { return a.About != "" && a.For != 0 && a.At != "" }},
}

var Traits = []Trait{
	{TraitClient, func(b *Beat) *bool { return &b.Clients }},
	{TraitService, services},
	{TraitReader, func(b *Beat) *bool { return &b.Readers }},
	{TraitQuestion, func(b *Beat) *bool { return &b.Questions }},
	{TraitAttachments, answerAttachments},
}

func isAbout(a Act) bool { return a.About != "" }

func says(a Act) bool { return a.About != "" && strings.TrimSpace(a.Reason) != "" }

func kindOf(name string) (Kind, bool) {
	i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.Name == name })
	if i < 0 {
		return Kind{}, false
	}
	return Kinds[i], true
}

func (a Act) Whole() bool {
	kind, known := kindOf(a.What)
	if !known || kind.Holds == nil {
		return false
	}
	texts := []string{a.About, a.To, a.At, a.Answer, a.Reason}
	texts = append(texts, a.Items...)
	for _, s := range a.Settings {
		texts = append(texts, s.Key, s.To)
	}
	if s := a.Story; s != nil {
		texts = append(texts, s.texts()...)
	}
	if c := a.Code; c != nil {
		if !kind.Code || !c.whole() {
			return false
		}
		texts = append(texts, c.texts()...)
	}
	if !ActID(a.ID) || !sound(texts) {
		return false
	}
	if len(a.Attachments) != 0 && (!kind.Files || ledger.AttachmentsFault(a.Attachments) != nil) {
		return false
	}
	return kind.Holds(a)
}

func Knowing() (b Beat) {
	for _, k := range Kinds {
		b.Kinds = append(b.Kinds, k.Name)
		if k.Flag != nil {
			*k.Flag(&b) = true
		}
	}
	for _, t := range Traits {
		*t.Flag(&b) = true
	}
	return b
}

func (b Beat) Takes() []string {
	names := []string{}
	for _, k := range Kinds {
		takes := slices.Contains(b.Kinds, k.Name) || k.Before && len(b.Kinds) == 0
		if k.Flag != nil {
			takes = *k.Flag(&b)
		}
		if takes {
			names = append(names, k.Name)
		}
	}
	for _, name := range b.Kinds {
		if _, known := kindOf(name); !known {
			names = append(names, name)
		}
	}
	return names
}

func (b Beat) Lacks() []string {
	names := []string{}
	for _, t := range Traits {
		if !*t.Flag(&b) {
			names = append(names, t.Name)
		}
	}
	return names
}
