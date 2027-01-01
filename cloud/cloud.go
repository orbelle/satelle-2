package cloud

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	ServerName = "satelle-server"
	HubName    = "satelle-hub"

	HealthPath    = "/healthz"
	LogzPath      = "/logz"
	DevicePath    = "/v1/device"
	TokenPath     = "/v1/token"
	RevokePath    = "/v1/revoke"
	KeysPath      = "/v1/keys"
	KeyPath       = "/v1/key"
	KeyRevokePath = "/v1/keys/revoke"
	ChallengePath = "/v1/challenge"
	KeyTokenPath  = "/v1/keys/token"
	FactoriesPath = "/v1/factories"
	ServicesPath  = "/v1/services"
	HeadPath      = "/v1/head"
	EventsPath    = "/v1/events"
	QueryPath     = "/v1/query"
	HostsPath     = "/v1/hosts"
	PrimePath     = "/v1/prime"
	NoticesPath   = "/v1/notices"
	HandBackPath  = "/v1/hand-back"
	LeadPath      = "/v1/lead"
	OrdersPath    = "/v1/orders"
	CommandsPath  = "/v1/commands"
	GitTokenPath  = "/v1/git-token"
	GitHubPath    = "/v1/github"
	AddressPath   = "/v1/address"
	RequestsPath  = "/v1/requests"
	ItemsPath     = "/v1/items/"
	HookPath      = "/hooks/resend"

	InvitationsPath = "/v1/invitations"
	AttachmentsPath = "/v1/attachments/"
	AttachmentsMost = 10
	AttachmentMost  = 10 << 20

	SlackEventsPath    = "/slack/events"
	SlackConnectedPath = "/slack/connected"

	GitHubConnectedPath = "/github/connected"
	GitHubHookPath      = "/hooks/github"

	signedFor      = "satelle login --key\n"
	checkSignedFor = "satelle check\n"

	CheckMark = "check."

	LeaseLife = 20 * time.Second

	KeysUnconfirmed = 2
	KeyLife         = 30 * 24 * time.Hour
)

const (
	ByPerson = "person"
	ByKey    = "key"
	ByDevice = "device"
)

const (
	Web          = "web"
	OpRefused    = "web.refused"
	OpTakenBack  = "web.taken-back"
	OpSlack      = "web.slack"
	OpGitHub     = "web.github"
	OpKey        = "web.key"
	OpAskedAgain = "host.asked-again"

	Slack  = "slack"
	GitHub = "github"
	NoRoom = "no new request is taken now"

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
	AboutProcess   = "process"
	ActLetter      = "letter"
	ActHeard       = "heard"
	ActCarried     = "carried"
	ActSlack       = "slack"
	ActGitHub      = "github"
	ActMachine     = "machine"
	ActKey         = "key"
	ActIssue       = "issue"
	ActDetach      = "detach"
	Yes            = "yes"
	No             = "no"

	ContributorAdd = "add"
	ContributorOut = "out"

	ScheduleStart  = "start"
	ScheduleHold   = "hold"
	ScheduleUnhold = "unhold"

	Mail    = "mail"
	Outside = "somebody outside"

	MailAsks    = "asks"
	MailLetIn   = "let-in"
	MailAnswers = "answers"
	MailOn      = "on"
	MailOff     = "off"
	MailDropped = "discarded"
	MailResumed = "resumed"

	LetterGiven = "given"
)

func Means(kind, host string) string {
	switch {
	case kind == ledger.KindAgent:
		return "an AI client"
	case host == Web:
		return "the page"
	case kind == ledger.KindSatelle:
		return "a script"
	}
	return "the terminal"
}

var (
	ErrNotFound = errors.New("not found")
	ErrNoFiles  = Refuse(http.StatusConflict, "No machine that takes files leads this factory now, and nothing was sent. Go back and send it without the files, or later.")
)

var actID = regexp.MustCompile(`^act_[0-9a-f]{32}$`)

func ActID(id string) bool { return actID.MatchString(id) }

func BackOf(act string) string {
	sum := sha256.Sum256([]byte(ActTakeBack + "\x00" + act))
	return "act_" + hex.EncodeToString(sum[:16])
}

func DetachOf(act string, n int) string {
	sum := sha256.Sum256([]byte(ActDetach + "\x00" + act + "\x00" + strconv.Itoa(n)))
	return "act_" + hex.EncodeToString(sum[:16])
}

type Detached struct {
	Act  string
	N    int
	By   string
	At   time.Time
	Gone bool
}

type Factory struct {
	Name  string
	Maker int64
}

type Aside struct {
	File   string `json:"file"`
	Events int    `json:"events"`
}

const (
	Working   = "working"
	Failing   = "failing"
	AtLimit   = "at its limit"
	Unchecked = "not checked lately"
)

type Agent struct {
	Name     string    `json:"name"`
	Program  string    `json:"program"`
	Model    string    `json:"model"`
	Effort   string    `json:"effort,omitempty"`
	Change   string    `json:"change,omitempty"`
	Fallback string    `json:"fallback,omitempty"`
	State    string    `json:"state"`
	Reason   string    `json:"reason,omitempty"`
	Until    time.Time `json:"until,omitzero"`
	Checked  time.Time `json:"checked,omitzero"`
}

var signedOut = regexp.MustCompile(`(?i)\b(not|please|must)( be)? (signed|logged|sign|log)[ -]?in(to)?\b|/login\b|\bauthenticat|\bunauthori[sz]ed\b|\boauth\b|\binvalid api key\b|\bkeyring\b`)

func SignedOut(reason string) bool { return signedOut.MatchString(reason) }

const notInstalled = " is not installed on this machine"

func NotInstalled(program string) string { return program + notInstalled }

func Absent(reason string) bool { return strings.Contains(reason, notInstalled) }

func Replaced(reason string) bool { return SignedOut(reason) || Absent(reason) }

func Away(reason string) string {
	switch {
	case Absent(reason):
		return "not installed"
	case SignedOut(reason):
		return "not signed in"
	}
	return "failing"
}

func StandIn(agents []Agent, name string) string {
	named := func(name string) Agent {
		i := slices.IndexFunc(agents, func(a Agent) bool { return a.Name == name })
		if i < 0 {
			return Agent{}
		}
		return agents[i]
	}
	a := named(name)
	if a.Fallback == "" || a.State != Failing {
		return ""
	}
	if other := named(a.Fallback); other.State != Working && other.State != AtLimit {
		return ""
	}
	return a.Fallback
}

const (
	IssueLife = 90 * 24 * time.Hour

	IssueCleared = "cleared"
)

type Issue struct {
	ID      string
	Key     string
	Kind    string
	Place   string
	Words   string
	Level   int
	Began   time.Time
	Ended   time.Time
	Entries []IssueEntry
}

type IssueEntry struct {
	At    time.Time
	What  string
	Level int
	Who   string
}

type Host struct {
	ID         int64     `json:"id"`
	Machine    string    `json:"machine"`
	Signed     string    `json:"signed_in_as"`
	ForWork    bool      `json:"for_work,omitempty"`
	Seen       time.Time `json:"seen"`
	Prime      bool      `json:"prime"`
	This       bool      `json:"this"`
	HandedBack bool      `json:"handed_back"`
	Aside      []Aside   `json:"aside,omitempty"`
	Version    string    `json:"version"`
	Agents     []Agent   `json:"agents"`
	Principal  string    `json:"principal,omitempty"`
	Gone       bool      `json:"gone"`
	Serves     bool      `json:"serves"`
	Does       string    `json:"does,omitempty"`
	Chose      string    `json:"chose,omitempty"`
	Manages    bool      `json:"manages,omitempty"`

	Attachments bool `json:"attachments,omitempty"`

	Offer json.RawMessage `json:"offer,omitempty"`
}

func (h Host) Duty() string { return cmp.Or(h.Does, staff.Lead) }

func (h Host) Leads() bool { return h.Duty() == staff.Lead }

func (h Host) TakesAny() bool { return h.Leads() || h.Does == staff.Work }

func (h Host) TakesNone() bool { return h.Does == staff.Watch || h.Does == staff.Nothing }

func (h Host) OfManager() bool { return h.Does == "" || h.Manages }

func (h Host) Whose() string { return cmp.Or(h.Principal, "somebody") }

func (h Host) Less() string {
	if h.Chose == "" {
		return ""
	}
	return fmt.Sprintf("%s was chosen, and %s has no right %s", h.Chose, h.Whose(), staff.Needs(h.Chose))
}

func (h Host) DoesNow() string {
	if less := h.Less(); less != "" {
		return h.Duty() + " (" + less + ")"
	}
	return h.Duty()
}

func (h Host) Worker() string { return fmt.Sprintf("host %d", h.ID) }

func NameOf(hosts []Host, id int64) string {
	i := slices.IndexFunc(hosts, func(h Host) bool { return h.ID == id })
	if i < 0 || hosts[i].Machine == "" {
		return fmt.Sprintf("machine %d", id)
	}
	name := hosts[i].Machine
	if slices.ContainsFunc(hosts, func(h Host) bool { return h.ID != id && h.Machine == name }) {
		return fmt.Sprintf("%s (machine %d)", name, id)
	}
	return name
}

func (h Host) Cannot() string {
	var said struct{ Cannot string }
	json.Unmarshal(h.Offer, &said)
	return said.Cannot
}

func (h Host) Stopped() bool {
	var said struct{ Stops bool }
	json.Unmarshal(h.Offer, &said)
	return said.Stops
}

func (h Host) Making() bool {
	var said struct{ Making, Stops bool }
	json.Unmarshal(h.Offer, &said)
	return said.Making && !said.Stops
}

type Turn struct {
	Host    int64     `json:"host"`
	Release string    `json:"release"`
	Since   time.Time `json:"since"`
}

func (h Host) Turn() (t Turn) {
	var said struct{ Turn Turn }
	json.Unmarshal(h.Offer, &said)
	return said.Turn
}

func (h Host) Given() string {
	var said struct{ Short string }
	json.Unmarshal(h.Offer, &said)
	return said.Short
}

func (h Host) Waits() map[string]string {
	var said struct{ Waits map[string]string }
	json.Unmarshal(h.Offer, &said)
	return said.Waits
}

func (h Host) Nowhere() []string {
	var said struct{ Nowhere []string }
	json.Unmarshal(h.Offer, &said)
	return said.Nowhere
}

func (h Host) Number() string { return fmt.Sprintf("m%d", h.ID) }

func Shorts(hosts []Host) map[int64]string {
	var names [][]string
	for _, h := range hosts {
		if h.Machine != "" {
			names = append(names, strings.Split(h.Machine, "-"))
		}
	}
	shared := 0
	for len(names) != 0 && !slices.ContainsFunc(names, func(parts []string) bool {
		return len(parts) < shared+2 || parts[shared] != names[0][shared]
	}) {
		shared++
	}
	shorts, given := map[int64]string{}, map[string]bool{}
	for _, h := range hosts {
		shorts[h.ID] = h.Given()
		given[h.Given()] = true
	}
	for _, h := range hosts {
		made := ""
		if h.ID != 0 {
			made = h.Number()
		} else if h.Machine != "" {
			made = strings.Join(strings.Split(h.Machine, "-")[shared:], "-")
		}
		if given[made] {
			made = ""
		}
		shorts[h.ID] = cmp.Or(shorts[h.ID], made, NameOf(hosts, h.ID))
	}
	for again := true; again; {
		again = false
		count := map[string]int{}
		for _, short := range shorts {
			count[short]++
		}
		for id, short := range shorts {
			if full := NameOf(hosts, id); count[short] > 1 && short != full {
				shorts[id], again = full, true
			}
		}
	}
	return shorts
}

type Load struct {
	At       time.Time `json:"at"`
	Measures []Measure `json:"measures"`
	Number   int       `json:"number"`
	Most     int       `json:"most"`
	Why      string    `json:"why"`
	By       string    `json:"by,omitempty"`
	Dynamic  bool      `json:"dynamic,omitempty"`
	Fewer    *Fewer    `json:"fewer,omitempty"`
	Short    *Shortage `json:"short,omitempty"`

	Held []Shortage `json:"held,omitempty"`
}

type Fewer struct {
	Most  int       `json:"most"`
	Until time.Time `json:"until"`
	For   []Overran `json:"for"`
	Was   int       `json:"was,omitempty"`
}

type Overran struct {
	Factory string `json:"factory,omitempty"`
	Item    string `json:"item,omitempty"`
	Of      string `json:"of,omitempty"`
	Limit   string `json:"limit"`
}

func (o Overran) String() string {
	if o.Item == "" {
		return fmt.Sprintf("an item of another factory ran out of a limit of %s", o.Limit)
	}
	return fmt.Sprintf("%s ran out of the limit of %s of %s", o.Item, o.Limit, o.Of)
}

func (f *Fewer) String() string {
	var said []string
	for _, o := range f.For {
		said = append(said, o.String())
	}
	return fmt.Sprintf("it takes at most %d until %s, because %s while other work ran here", f.Most, f.Until.Local().Format(time.RFC3339), strings.Join(said, " and "))
}

func (f *Fewer) At(now time.Time) *Fewer {
	if f == nil || !now.Before(f.Until) {
		return nil
	}
	return f
}

func (f *Fewer) With(o *Fewer, now time.Time) *Fewer {
	if f, o = f.At(now), o.At(now); f == nil || o == nil {
		return cmp.Or(f, o)
	}
	both := Fewer{min(f.Most, o.Most), f.Until, slices.Clone(f.For), max(f.Was, o.Was)}
	if o.Until.After(f.Until) {
		both.Until = o.Until
	}
	for _, one := range o.For {
		if !slices.Contains(both.For, one) {
			both.For = append(both.For, one)
		}
	}
	return &both
}

func (f *Fewer) Same(o *Fewer) bool {
	if f == nil || o == nil {
		return f == o
	}
	return f.Most == o.Most && f.Until.Equal(o.Until) && f.Was == o.Was && slices.Equal(f.For, o.For)
}

type Shortage struct {
	Measure string    `json:"measure"`
	Why     string    `json:"why"`
	Since   time.Time `json:"since"`
}

func (s Shortage) String() string { return "short of memory: " + s.Why }

const (
	MeasureSwap = "swap"
	MeasureDisk = "memory disk"
	MeasureLoad = "load"
)

func (s Shortage) OfRoom() bool { return s.Measure != MeasureLoad }

func (l Load) HeldBy() string {
	var whys []string
	for _, s := range l.Held {
		whys = append(whys, s.Why)
	}
	return strings.Join(whys, "; ")
}

func (l Load) OutOfRoom() (held []Shortage) {
	for _, s := range l.Held {
		if s.OfRoom() {
			held = append(held, s)
		}
	}
	return held
}

type Measure struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Fault string  `json:"fault,omitempty"`
	Of    string  `json:"of,omitempty"`
}

func (m Measure) Called() string {
	if m.Name == MeasureDisk && m.Of != "" {
		return m.Name + " " + m.Of
	}
	return m.Name
}

func (m Measure) Amount() string {
	if m.Name == MeasureLoad {
		return fmt.Sprintf("%v for each of %s processors", m.Value, m.Of)
	}
	return fmt.Sprintf("%v%%", m.Value)
}

const (
	OfAgent    = "agent "
	OfCommands = "commands of agent "
	OfSecret   = "secret "
	OfRemote   = "a git remote of repository "
	OfWord     = "the word "
	OnPrime    = " on the prime"
	KeptApart  = "agents kept from secrets"
)

type Lack struct {
	What string
	Why  string
}

func (l Lack) SignIn() bool {
	return strings.HasPrefix(l.What, OfSecret) || strings.HasPrefix(l.What, OfRemote)
}

func Lacking(lacks map[string]string) (all []Lack) {
	for _, what := range slices.Sorted(maps.Keys(lacks)) {
		if !strings.HasPrefix(what, OfAgent) && !strings.HasPrefix(what, OfWord) {
			all = append(all, Lack{what, lacks[what]})
		}
	}
	return all
}

const (
	CheckRuns   = "running"
	CheckPassed = "passed"
	CheckFailed = "failed"
	CheckAgain  = "checked again"
)

type Part struct {
	Name   string    `json:"name"`
	Passed bool      `json:"passed"`
	Narrow bool      `json:"narrow,omitempty"`
	Due    bool      `json:"due,omitempty"`
	Why    string    `json:"why,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

type Check struct {
	State    string    `json:"state"`
	At       time.Time `json:"at,omitzero"`
	Parts    []Part    `json:"parts,omitempty"`
	Answered []string  `json:"answered,omitempty"`
}

func (c Check) Lacks() (parts []Part) {
	for _, p := range c.Parts {
		if !p.Passed && !p.Narrow && p.Why != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

func (c Check) Says() string {
	var said []string
	switch c.State {
	case CheckPassed:
		return ""
	case CheckRuns:
		return "its machine check has not ended"
	case CheckAgain:
		for _, p := range c.Parts {
			if p.Due && !p.Narrow {
				said = append(said, p.Name)
			}
		}
		return strings.TrimSuffix("its machine check waits for what is checked again: "+strings.Join(said, ", "), ": ")
	}
	for _, p := range c.Lacks() {
		said = append(said, p.Name+": "+p.Why)
	}
	return "its machine check has not passed: " + strings.Join(said, "; ")
}

func (h Host) Check() *Check {
	var said struct{ Check *Check }
	json.Unmarshal(h.Offer, &said)
	return said.Check
}

func WithoutParts(lacks []Lack, c *Check) []Lack {
	if c == nil {
		return lacks
	}
	return slices.DeleteFunc(slices.Clone(lacks), func(l Lack) bool {
		return slices.ContainsFunc(c.Parts, func(p Part) bool { return p.Name == l.What && !p.Narrow })
	})
}

func (h Host) Lacks() []Lack {
	var offer struct{ Lacks map[string]string }
	if h.Gone || json.Unmarshal(h.Offer, &offer) != nil {
		return nil
	}
	return Lacking(offer.Lacks)
}

func (h Host) Load() *Load {
	var offer struct{ Load *Load }
	if h.Gone || !h.Serves || h.TakesNone() || json.Unmarshal(h.Offer, &offer) != nil {
		return nil
	}
	return offer.Load
}

func (h Host) ShortOfMemory() bool {
	var offer struct{ Load struct{ Short *Shortage } }
	return json.Unmarshal(h.Offer, &offer) == nil && offer.Load.Short != nil
}

type can struct {
	Items   int
	Full    string
	Pressed string
}

func (h Host) can() (c can) {
	if json.Unmarshal(h.Offer, &c) != nil {
		return can{}
	}
	return c
}

func (h Host) Type() string {
	var offer struct{ Type string }
	if json.Unmarshal(h.Offer, &offer) != nil {
		return ""
	}
	return offer.Type
}

func (h Host) Tags() []string {
	var offer struct{ Tags []string }
	if json.Unmarshal(h.Offer, &offer) != nil {
		return nil
	}
	return offer.Tags
}

func (h Host) MaxStories() int {
	var offer struct {
		MaxStories int `json:"max_stories"`
	}
	if json.Unmarshal(h.Offer, &offer) != nil {
		return 0
	}
	return offer.MaxStories
}

func (h Host) CanRun() []string {
	var offer struct {
		CanRun []string `json:"can_run"`
	}
	if json.Unmarshal(h.Offer, &offer) != nil {
		return nil
	}
	return offer.CanRun
}

func (h Host) LastResort() bool {
	roles := staff.MachineRoles(h.CanRun())
	return len(roles) != 0 && !slices.Contains(roles, staff.Lead)
}

func (h Host) Kind(roles []string) string {
	if h.Prime || slices.Equal(roles, []string{staff.Lead}) {
		return staff.Lead
	}
	return staff.Worker
}

func (h Host) Full() string { return h.can().Full }

type Room struct {
	Items int       `json:"items"`
	Since time.Time `json:"since"`
	Full  []int64   `json:"full"`
}

func (h Host) Room() *Room {
	var offer struct{ Room *Room }
	if !h.Prime || h.Gone || !h.Serves || json.Unmarshal(h.Offer, &offer) != nil {
		return nil
	}
	return offer.Room
}

func (h Host) Takes() (number, most int, limit string, ok bool) {
	l, c := h.Load(), h.can()
	switch {
	case l == nil:
		return 0, 0, "", false
	case l.Short != nil:
		return 0, l.Most, limits(l.Short.Measure), true
	case c.Full != "":
		return 0, l.Most, limits(c.Pressed), true
	case l.Number < l.Most:
		return l.Number, l.Most, limits(l.By), true
	}
	return l.Number, l.Most, "", true
}

func limits(measure string) string {
	switch {
	case strings.HasPrefix(measure, "cpu"):
		return "processors"
	case strings.Contains(measure, "memory"):
		return "memory"
	case strings.HasPrefix(measure, "io"):
		return "disk"
	}
	return "load"
}

func (h Host) Places() int {
	if h.Gone || !h.Serves || h.TakesNone() {
		return 0
	}
	if l := h.Load(); l != nil {
		return l.Most
	}
	return h.can().Items
}

func (h Host) TakesLess() (why []string) {
	switch cannot := h.Cannot(); {
	case cannot != "" && !h.Gone:
		why = append(why, "cannot work: "+cannot)
	case h.Gone || !h.Serves:
		why = append(why, "its serve does not run")
	case h.TakesNone():
		why = append(why, "it takes no work: it does "+h.DoesNow())
	case !h.Prime && h.can().Items == 0:
		why = append(why, "it does not say what it can do")
	}
	return why
}

func (h Host) HeldBack() string {
	l, full := h.Load(), h.Full()
	if l == nil {
		return ""
	}
	if l.Short != nil {
		return "held back: " + l.andFewer(l.Short.String())
	}
	if len(l.Held) != 0 {
		return "held back: " + l.andFewer(l.HeldBy())
	}
	var by []string
	switch {
	case l.By != "":
		by = append(by, "held back by "+l.By+": "+l.Why)
	case l.Dynamic && l.Number == l.Most && len(l.Measures) != 0:
		by = append(by, "dynamic: "+l.Why)
	case full == "":
		return "no limit holds it back: " + l.Why
	}
	if full != "" {
		by = append(by, "held back: "+full)
	}
	return strings.Join(by, "; ")
}

func (l Load) andFewer(why string) string {
	if l.Fewer == nil || !l.Dynamic {
		return why
	}
	return why + "; " + l.Fewer.String()
}

func (l Load) Takes() string {
	if l.Short != nil {
		return "takes no new work, " + l.andFewer(l.Short.String())
	}
	if len(l.Held) != 0 {
		return "takes no further item, held back: " + l.andFewer(l.HeldBy())
	}
	if l.Dynamic && l.Number == l.Most {
		items := "items"
		if l.Number == 1 {
			items = "item"
		}
		return fmt.Sprintf("takes %d %s at once, dynamic: %s", l.Number, items, l.Why)
	}
	return fmt.Sprintf("takes %d of %d items at once: %s", l.Number, l.Most, l.Why)
}

func (l Load) Measured() string {
	if len(l.Measures) == 0 {
		return "not measured yet"
	}
	var said []string
	for _, m := range l.Measures {
		if m.Fault != "" {
			said = append(said, m.Name+" cannot be read")
		} else {
			said = append(said, m.Called()+" "+m.Amount())
		}
	}
	return strings.Join(said, ", ")
}

type Program struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Build   string `json:"build"`
	Unread  string `json:"unread,omitempty"`
	Stays   string `json:"stays,omitempty"`
	Waits   bool   `json:"waits,omitempty"`
}

const unsaid = "does not say which satelle it runs"

func (p Program) String() string {
	line := "satelle " + p.Version
	if p.Commit != "" {
		line += " commit " + p.Commit
	}
	if p.Build != "" {
		line += " " + p.Build
	}
	return line
}

func (p Program) Same(o Program) bool {
	return p.Version == o.Version && (p.Build == "" || o.Build == "" || p.Commit == o.Commit && p.Build == o.Build)
}

func (h Host) SessionHeard() time.Time {
	var offer struct{ Session time.Time }
	if json.Unmarshal(h.Offer, &offer) != nil {
		return time.Time{}
	}
	return offer.Session
}

func (h Host) Runs() *Program {
	var offer struct{ Runs *Program }
	if json.Unmarshal(h.Offer, &offer) == nil && offer.Runs != nil {
		return offer.Runs
	}
	if h.Version == "" {
		return nil
	}
	return &Program{Version: h.Version}
}

func PrimeOf(hosts []Host) (Host, bool) {
	i := slices.IndexFunc(hosts, func(h Host) bool { return h.Prime })
	if i < 0 {
		return Host{}, false
	}
	return hosts[i], true
}

func PrimeRuns(hosts []Host) string {
	prime, found := PrimeOf(hosts)
	if !found {
		return "no machine leads now"
	}
	if p := prime.Runs(); p != nil {
		return "the lead runs " + p.String()
	}
	return "the lead " + unsaid
}

type Compared struct {
	Program string
	Differs bool
	Unread  string
	Stays   string
	Waits   bool
}

func (h Host) Compared(hosts []Host) Compared {
	p := h.Runs()
	if p == nil {
		return Compared{Program: unsaid}
	}
	c := Compared{Program: p.String()}
	if p.Unread != "" {
		c.Unread = "it runs " + c.Program + ", which cannot read " + p.Unread + ", and " + PrimeRuns(hosts)
	}
	prime, found := PrimeOf(hosts)
	if !found || h.Prime {
		return c
	}
	of := prime.Runs()
	c.Differs = of != nil && !p.Same(*of)
	c.Waits = c.Differs && p.Waits
	if p.Stays != "" && (of == nil || c.Differs) {
		c.Stays = "it does not follow the lead: " + p.Stays
	}
	return c
}

func PageOf(factory string) string { return "/f/" + url.PathEscape(factory) + "/" }

func StoryAt(id string) string { return "stories/" + url.PathEscape(id) }

func ViewAt(kind, name string) string {
	if name == "" {
		return kind
	}
	return kind + "/" + url.PathEscape(name)
}

func (h Host) Name() string { return fmt.Sprintf("%s (host %d)", h.Machine, h.ID) }

var recorded = regexp.MustCompile(`^(?:(.+) \(host (\d+)\)|host (\d+))$`)

func Recorded(name string) (h Host, ok bool) {
	said := recorded.FindStringSubmatch(name)
	if said == nil {
		return h, false
	}
	id, err := strconv.ParseInt(said[2]+said[3], 10, 64)
	return Host{ID: id, Machine: said[1]}, err == nil
}

func Called(name string, hosts []Host) string {
	h, ok := Recorded(name)
	if !ok {
		return name
	}
	if h.Machine != "" && !slices.ContainsFunc(hosts, func(o Host) bool { return o.ID == h.ID }) {
		hosts = append(slices.Clip(hosts), h)
	}
	return NameOf(hosts, h.ID)
}

func Short(name string, hosts []Host) string {
	if h, ok := Recorded(name); ok {
		if short := Shorts(hosts)[h.ID]; short != "" {
			return short
		}
	}
	return Called(name, hosts)
}

type Lease struct {
	ID           int64  `json:"id,omitempty"`
	Event        uint64 `json:"event,omitempty"`
	Turn         int    `json:"turn,omitempty"`
	Host         int64  `json:"host,omitempty"`
	Milliseconds int64  `json:"milliseconds,omitempty"`
	Result       string `json:"result,omitempty"`
}

type Act struct {
	ID     string `json:"id"`
	By     string `json:"by"`
	What   string `json:"what"`
	About  string `json:"about"`
	To     string `json:"to,omitempty"`
	At     string `json:"at,omitempty"`
	For    uint64 `json:"for,omitempty"`
	Answer string `json:"answer,omitempty"`
	Reason string `json:"reason,omitempty"`
	Story  *Story `json:"story,omitempty"`
	Alert  *Alert `json:"alert,omitempty"`
	Code   *Code  `json:"code,omitempty"`
	Key    *Key   `json:"key,omitempty"`

	Made   time.Time `json:"made,omitzero"`
	Handed bool      `json:"handed,omitempty"`
	Back   bool      `json:"back,omitempty"`
	Event  uint64    `json:"event,omitempty"`

	Person   string `json:"person,omitempty"`
	BackBy   string `json:"back_by,omitempty"`
	Proposed string `json:"proposed,omitempty"`
	Maker    string `json:"maker,omitempty"`
	Service  bool   `json:"service,omitempty"`
	Reader   bool   `json:"reader,omitempty"`

	BackAt time.Time `json:"back_at,omitzero"`

	Process bool     `json:"process,omitempty"`
	Items   []string `json:"items,omitempty"`

	Settings []Setting `json:"settings,omitempty"`

	Attachments []ledger.Attachment `json:"attachments,omitempty"`
}

type Setting struct {
	Key string `json:"key"`
	To  string `json:"to,omitempty"`
}

func AboutMachine(name string) string { return "machine " + name }

func (a Act) Waiting() bool { return a.Proposed != "" && a.Proposed == a.By }

func (a Act) Whole() bool {
	texts := []string{a.About, a.To, a.At, a.Answer, a.Reason}
	texts = append(texts, a.Items...)
	for _, s := range a.Settings {
		texts = append(texts, s.Key, s.To)
	}
	if s := a.Story; s != nil {
		texts = append(texts, s.texts()...)
	}
	if c := a.Code; c != nil {
		if a.What != ActRequest && a.What != ActHandIn || !c.whole() {
			return false
		}
		texts = append(texts, c.texts()...)
	}
	if !ActID(a.ID) || !sound(texts) {
		return false
	}
	if len(a.Attachments) != 0 && (!slices.Contains([]string{ActReply, ActAnswer, ActTell, ActRequest}, a.What) || ledger.AttachmentsFault(a.Attachments) != nil) {
		return false
	}
	switch a.What {
	case ActMove:
		return a.About != "" && a.For != 0 && a.To != ""
	case ActAnswer:
		return a.About != "" && a.For != 0 && (a.Answer == Yes || a.Answer == No)
	case ActReply:
		return a.About != "" && a.For != 0 && a.Answer != ""
	case ActTakeBack:
		return a.About != "" && a.For != 0
	case ActDetach:
		return a.About != "" && a.For != 0 && a.At != ""
	case ActStart, ActUnhold:
		return a.About != ""
	case ActWording:
		return a.About != "" && a.To != "" && a.For != 0 && a.Story != nil && strings.TrimSpace(a.Story.Title) != ""
	case ActRaise:
		return a.About != "" && a.To != "" && a.For != 0
	case ActMessage, ActTalk, ActTell:
		return a.About != "" && strings.TrimSpace(a.Reason) != ""
	case ActHold:
		return a.About != "" && a.Reason != ""
	case ActContributor:
		return a.About != "" && a.At != "" && (a.To == ContributorAdd || a.To == ContributorOut)
	case ActSchedule:
		return a.About != "" && slices.Contains([]string{ScheduleStart, ScheduleHold, ScheduleUnhold}, a.To) && (a.To != ScheduleHold || a.Reason != "")
	case ActSetting:
		return a.About != "" && strings.TrimSpace(a.Reason) != "" && len(a.Settings) != 0 && !slices.ContainsFunc(a.Settings, func(s Setting) bool { return s.Key == "" })
	case ActNew:
		return a.About == "" && a.For == 0 && a.Story != nil
	case ActRequest:
		return a.About == "" && a.For == 0 && a.Story != nil && a.Story.Asks()
	case ActChange:
		return a.About != "" && a.For != 0 && a.Story != nil
	case ActHandIn:
		return a.About != "" && a.Story == nil && a.Code != nil
	case ActTake:
		return a.About == AboutProcess && len(a.Items) != 0 && !slices.Contains(a.Items, "")
	case ActDecline:
		return a.About != "" && strings.TrimSpace(a.Reason) != ""
	}
	return false
}

type Alert struct {
	Kind   string `json:"kind"`
	Mark   string `json:"mark,omitempty"`
	Fresh  string `json:"fresh,omitempty"`
	Notice bool   `json:"notice,omitempty"`
	Count  int    `json:"count,omitempty"`
}

const (
	KindAlert    = "alert"
	KindResolved = "resolved"
	KindQuestion = "question"

	TextMost = 100 << 10
	lineMost = 255
	linkMost = 2048
)

type Post struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Kind  string `json:"kind,omitempty"`
	Mark  string `json:"mark,omitempty"`
	Link  string `json:"link,omitempty"`
}

type Posted struct {
	Request string `json:"request"`
	Fault   string `json:"fault,omitempty"`
	Wait    int    `json:"wait_seconds,omitempty"`
}

func oneLine(text string) bool {
	return len(text) <= lineMost && strings.TrimSpace(text) != "" && !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp)
	})
}

func (p Post) Fault() error {
	wrong := func(format string, args ...any) error { return Refuse(http.StatusBadRequest, format, args...) }
	switch {
	case p.Kind != "" && p.Kind != KindAlert && p.Kind != KindResolved && p.Kind != KindQuestion:
		return wrong("kind is %s, %s or %s", KindAlert, KindResolved, KindQuestion)
	case !oneLine(p.Title):
		return wrong("title is one line of 1 to %d bytes", lineMost)
	case strings.TrimSpace(p.Text) == "" || !sound([]string{p.Text}):
		return wrong("text may not be blank or hold a zero byte")
	case len(p.Text) > TextMost:
		return Refuse(http.StatusRequestEntityTooLarge, "text is larger than %d bytes", TextMost)
	case p.Mark != "" && !oneLine(p.Mark):
		return wrong("mark is one line of 1 to %d bytes", lineMost)
	case p.Mark == "" && p.Kind == KindResolved:
		return wrong("a post of the kind %s needs the mark of the fault", KindResolved)
	case p.Mark == "" && p.Kind == KindQuestion:
		return wrong("a post of the kind %s needs a mark of its own", KindQuestion)
	}
	if p.Link == "" {
		return nil
	}
	u, err := url.Parse(p.Link)
	if err != nil || len(p.Link) > linkMost || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" || strings.ContainsFunc(p.Link, unicode.IsSpace) {
		return wrong("link is an address that begins with https:// or http://, of at most %d bytes", linkMost)
	}
	return nil
}

func (a Act) Placed() string {
	if a.Event != 0 {
		return a.About
	}
	return a.Alert.Fresh
}

type Code struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	Commit     string `json:"commit"`
	Fork       string `json:"fork,omitempty"`
}

func (c Code) texts() []string { return []string{c.Repository, c.Branch, c.Commit, c.Fork} }

func (c Code) whole() bool { return c.Repository != "" && c.Branch != "" && c.Commit != "" }

type Story struct {
	Title      string   `json:"title"`
	Text       string   `json:"text,omitempty"`
	Category   string   `json:"category,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Repository string   `json:"repository,omitempty"`
	Source     string   `json:"source,omitempty"`
	SourceName string   `json:"source_name,omitempty"`
	Link       string   `json:"link,omitempty"`
}

func (s Story) texts() []string {
	return append([]string{s.Title, s.Text, s.Category, s.Repository, s.Source, s.SourceName, s.Link}, s.Tags...)
}

func sound(texts []string) bool {
	return !slices.ContainsFunc(texts, func(text string) bool { return !utf8.ValidString(text) || strings.Contains(text, "\x00") })
}

func (s Story) Asks() bool { return sound(s.texts()) && strings.TrimSpace(s.Text) != "" }

func (s Story) Named() string {
	if title := strings.TrimSpace(s.Title); title != "" {
		return title
	}
	first, _, _ := strings.Cut(strings.TrimSpace(s.Text), "\n")
	return strings.TrimSpace(first)
}

const (
	OrderTrouble = "trouble"
	OrderFinding = "finding"
)

type Order struct {
	ID    string `json:"id"`
	What  string `json:"what"`
	About string `json:"about,omitempty"`
	Story *Story `json:"story,omitempty"`
	Code  *Code  `json:"code,omitempty"`
	Host  int64  `json:"host,omitempty"`

	Process bool   `json:"process,omitempty"`
	Raise   *Raise `json:"raise,omitempty"`

	Finding *Finding `json:"finding,omitempty"`
}

type Finding struct {
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Agent   string `json:"agent"`
	Session string `json:"session"`
}

type Raise struct {
	Kind    string `json:"kind"`
	Wrong   string `json:"wrong"`
	Mends   string `json:"mends,omitempty"`
	Same    uint64 `json:"same,omitempty"`
	Agent   string `json:"agent"`
	Session string `json:"session"`
}

type Answer struct {
	ID      string `json:"id"`
	Story   string `json:"story,omitempty"`
	Refused string `json:"refused,omitempty"`

	Out    []byte `json:"out,omitempty"`
	Err    []byte `json:"err,omitempty"`
	Exit   *int   `json:"exit,omitempty"`
	Handed bool   `json:"handed,omitempty"`
}

type Command struct {
	ID       string   `json:"id"`
	Act      string   `json:"act"`
	Args     []string `json:"args,omitempty"`
	Text     []byte   `json:"text,omitempty"`
	Commit   string   `json:"commit,omitempty"`
	Terminal bool     `json:"terminal,omitempty"`

	By      string `json:"by"`
	Kind    string `json:"kind"`
	Session string `json:"session,omitempty"`

	Host    int64  `json:"host,omitempty"`
	Account string `json:"account,omitempty"`
}

type Beat struct {
	Leaves  bool    `json:"leaves"`
	Aside   []Aside `json:"aside"`
	Version string  `json:"version"`
	Agents  []Agent `json:"agents"`

	Offer json.RawMessage `json:"offer,omitempty"`
	Holds []Lease         `json:"holds,omitempty"`
	Term  uint64          `json:"term,omitempty"`
	Gives []Lease         `json:"gives,omitempty"`
	Ends  []int64         `json:"ends,omitempty"`
	Acts  bool            `json:"acts,omitempty"`
	Grace *int64          `json:"grace,omitempty"`

	Answers []Answer `json:"answers,omitempty"`

	Clients bool `json:"clients,omitempty"`
	Members bool `json:"members,omitempty"`
	Mail    bool `json:"mail,omitempty"`
	Letters bool `json:"letters,omitempty"`

	Services bool `json:"services,omitempty"`
	Readers  bool `json:"readers,omitempty"`
	Duties   bool `json:"duties,omitempty"`
	Slack    bool `json:"slack,omitempty"`
	GitHub   bool `json:"github,omitempty"`
	Machines bool `json:"machines,omitempty"`
	Issues   bool `json:"issues,omitempty"`
	Keys     bool `json:"keys,omitempty"`
	Commands bool `json:"commands,omitempty"`

	Questions bool `json:"questions,omitempty"`

	Attachments       bool `json:"attachments,omitempty"`
	AnswerAttachments bool `json:"answer_attachments,omitempty"`
}

type Naming struct {
	Term         uint64 `json:"term"`
	Prime        bool   `json:"prime"`
	Yield        bool   `json:"yield"`
	Milliseconds int64  `json:"milliseconds"`
	Head         Head   `json:"head"`
	Hosts        []Host `json:"hosts"`

	Leases []Lease `json:"leases,omitempty"`
	Acts   []Act   `json:"acts,omitempty"`
	Orders []Order `json:"orders,omitempty"`

	Commands []Command `json:"commands,omitempty"`

	Left   []Host `json:"left,omitempty"`
	Others bool   `json:"others,omitempty"`

	Told map[int64][]byte `json:"-"`
}

func (h Host) Told() ([]byte, error) {
	return json.Marshal(struct {
		Aside   []Aside         `json:"aside,omitempty"`
		Version string          `json:"version"`
		Agents  []Agent         `json:"agents"`
		Offer   json.RawMessage `json:"offer,omitempty"`
	}{h.Aside, h.Version, h.Agents, h.Offer})
}

func (n Naming) Append(to []byte) ([]byte, error) {
	type naming Naming
	rest, err := json.Marshal(struct {
		naming
		Left  []Host `json:"left,omitempty"`
		Hosts []Host `json:"hosts"`
	}{naming(n), nil, []Host{}})
	if err != nil {
		return to, err
	}
	size := len(rest)
	for _, told := range n.Told {
		size += len(told) + 512
	}
	to = append(slices.Grow(to, size), rest[:len(rest)-len("]}")]...)
	if to, err = n.list(to, n.Hosts); err != nil {
		return to, err
	}
	if len(n.Left) != 0 {
		if to, err = n.list(append(to, `],"left":[`...), n.Left); err != nil {
			return to, err
		}
	}
	return append(to, "]}"...), nil
}

func (n Naming) list(to []byte, hosts []Host) ([]byte, error) {
	for i, h := range hosts {
		if i != 0 {
			to = append(to, ',')
		}
		told, err := n.Told[h.ID], error(nil)
		if told == nil {
			if told, err = h.Told(); err != nil {
				return to, err
			}
		}
		rest, err := json.Marshal(struct {
			Host
			Aside   []Aside         `json:"aside,omitempty"`
			Version string          `json:"version,omitempty"`
			Agents  []Agent         `json:"agents,omitempty"`
			Offer   json.RawMessage `json:"offer,omitempty"`
		}{Host: h})
		if err != nil {
			return to, err
		}
		to = append(append(append(to, rest[:len(rest)-1]...), ','), told[1:]...)
	}
	return to, nil
}

type Reader interface {
	Factories(ctx context.Context, account int64) ([]Factory, error)
	Head(ctx context.Context, account int64, factory string) (Head, error)
	Events(ctx context.Context, account int64, factory string, after uint64) ([]ledger.Event, error)
	Follow(ctx context.Context, account int64, factory string, after uint64, each func(ledger.Event) error) error
	Hosts(ctx context.Context, account int64, factory string) ([]Host, error)
	Acts(ctx context.Context, account int64, factory string, about ...string) ([]Act, error)
}

type Health struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Machine  string `json:"machine"`
	Database bool   `json:"database"`
	Schema   int    `json:"schema"`
}

type Errors struct {
	Route string `json:"route"`
	Shows string `json:"shows"`
	Count uint64 `json:"count"`
}

type Vitals struct {
	Started    time.Time `json:"started,omitzero"`
	DatabaseMS *float64  `json:"database_ms,omitempty"`
	Errors     []Errors  `json:"errors,omitzero"`
}

func Milliseconds(took time.Duration) float64 { return float64(took.Microseconds()) / 1000 }

type CopyStands struct {
	Name     string    `json:"name"`
	Version  string    `json:"version"`
	Commit   string    `json:"commit"`
	Machine  string    `json:"machine,omitempty"`
	Heard    time.Time `json:"heard"`
	Silent   bool      `json:"silent"`
	Database bool      `json:"database"`
	Vitals
}

type HubStands struct {
	Answers *bool    `json:"answers,omitempty"`
	MS      *float64 `json:"ms,omitempty"`
	Own     bool     `json:"server_does_its_work,omitempty"`
}

type LiveRows struct {
	Behind uint64    `json:"events_behind"`
	Since  time.Time `json:"since,omitzero"`
}

type Services struct {
	Factory  string       `json:"factory"`
	Copies   []CopyStands `json:"copies"`
	Hub      HubStands    `json:"hub"`
	LiveRows LiveRows     `json:"live_rows"`
}

const LinesKept = 500

type Line struct {
	At   time.Time
	N    int64
	Text string
}

type Copy struct {
	Health
	Vitals
	ID      string
	Heard   time.Time
	Silent  bool
	Figures string
	Lines   []Line
}

type Person struct {
	Name    string
	Role    string
	Rights  []string
	Address string
	Last    time.Time
	Stays   string
	Roles   []string
	Service bool
	Reader  bool
}

const InvitationPath = "/invitation/"

type Invitation struct {
	ID      int64
	Factory string
	Name    string
	Role    string
	By      string
	Address string
	Expires time.Time
	State   string
	Why     string
	Stood   *time.Time
}

func (i Invitation) Mailed() string {
	switch i.State {
	case "":
		return "not mailed"
	case staff.Bounced:
		return "came back"
	}
	return i.State
}

const (
	InvitationInvite   = "invite"
	InvitationAgain    = "again"
	InvitationWithdraw = "withdraw"
)

type AskInvitations struct {
	Factory    string `json:"factory"`
	Do         string `json:"do,omitempty"`
	Address    string `json:"address,omitempty"`
	Name       string `json:"name,omitempty"`
	Role       string `json:"role,omitempty"`
	Sure       bool   `json:"sure,omitempty"`
	Invitation int64  `json:"invitation,omitempty"`
}

type InvitationsTold struct {
	Link        string           `json:"link,omitempty"`
	Invitations []InvitationTold `json:"invitations,omitzero"`
}

type InvitationTold struct {
	ID      int64     `json:"id"`
	Address string    `json:"address"`
	Name    string    `json:"name"`
	Role    string    `json:"role"`
	By      string    `json:"by"`
	Expires time.Time `json:"expires"`
	Mail    string    `json:"mail"`
	Why     string    `json:"why,omitempty"`
}

type Crew struct {
	People      []Person
	Invitations []Invitation
	Roles       []string
	Rights      map[string][]string
	Mail        bool
	Slack       bool
	GitHub      bool
	Keys        bool
}

type CrewChange struct {
	Do         string
	Name       string
	Role       string
	Address    string
	Invitation int64
}

type SlackLink struct {
	Workspace string
	Channels  []SlackChannel
	Connect   string
	Fault     string
	Since     time.Time
	Stopped   bool
	Waits     int
}

type SlackChannel struct{ ID, Name string }

type SlackChange struct{ Do, Channel string }

type GitHubLink struct {
	Installation int64
	Account      string
	Gone         bool
	Suspended    bool
	Fault        bool
	Repositories []GitHubRepository
	Offers       []GitHubInstallation
	Choose       string
	Install      string
	Label        string
	Hears        bool
}

type AskGitToken struct {
	Factory string `json:"factory"`
}

type GitToken struct {
	Token string    `json:"token"`
	Ends  time.Time `json:"ends"`
	Host  string    `json:"host"`
}

const (
	GitHubConnect    = "connect"
	GitHubRemove     = "remove"
	GitHubDisconnect = "disconnect"

	GitHubBelongs   = "belongs"
	GitHubFree      = "free"
	GitHubUnreached = "unreached"
	GitHubElsewhere = "elsewhere"
)

type AskGitHub struct {
	Factory      string   `json:"factory"`
	Do           string   `json:"do,omitempty"`
	Organisation string   `json:"organisation,omitempty"`
	Repositories []string `json:"repositories,omitempty"`
}

type GitHubTold struct {
	Connected    bool          `json:"connected"`
	Organisation string        `json:"organisation,omitempty"`
	Uninstalled  bool          `json:"uninstalled,omitempty"`
	Suspended    bool          `json:"suspended,omitempty"`
	Repositories []GitHubHeld  `json:"repositories"`
	Named        []GitHubNamed `json:"named,omitempty"`
}

type GitHubHeld struct {
	Name string `json:"name"`
	Lost bool   `json:"lost,omitempty"`
}

type GitHubNamed struct {
	Name string `json:"name"`
	Is   string `json:"is"`
}

type GitHubInstallation struct {
	ID      int64
	Account string
}

type GitHubRepository struct {
	ID        int64
	Name      string
	Connected bool
	Elsewhere bool
	Lost      bool
}

type GitHubChange struct {
	Do           string
	Installation int64
	Repositories []int64
	Label        string
}

type Fault struct {
	Status  int    `json:"-"`
	Text    string `json:"fault"`
	Removed bool   `json:"removed,omitempty"`

	Wait time.Duration `json:"-"`
}

var ErrRemoved = Fault{Status: http.StatusNotFound, Text: "this machine was removed from this factory, and satelle join brings it back", Removed: true}

func (f Fault) Error() string { return f.Text }

func Refuse(status int, format string, args ...any) error {
	return Fault{Status: status, Text: fmt.Sprintf(format, args...)}
}

type Asked struct {
	Machine string `json:"machine"`
	Device  bool   `json:"device"`
}

type Device struct {
	Code    string `json:"device_code"`
	Word    string `json:"user_code"`
	Address string `json:"address"`
	Every   int    `json:"every_seconds"`
}

type Redeem struct {
	Code     string `json:"device_code"`
	Replaces string `json:"replaces"`
}

type Address struct {
	Hub string `json:"hub"`
}

type Credential struct {
	Token     string `json:"token"`
	Principal string `json:"principal"`
	Hub       string `json:"hub"`
	Key       string `json:"key,omitempty"`
	Work      bool   `json:"work,omitempty"`
	Factory   string `json:"factory,omitempty"`
}

type NewKey struct {
	Name    string `json:"name"`
	Public  []byte `json:"public"`
	Factory string `json:"factory"`
	Machine string `json:"machine"`
	Work    bool   `json:"work,omitempty"`
}

type Key struct {
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	Factory     string    `json:"factory"`
	Made        time.Time `json:"made"`
	Used        time.Time `json:"used"`
	Work        bool      `json:"work,omitempty"`
	Machine     string    `json:"machine,omitempty"`
	Unconfirmed bool      `json:"unconfirmed,omitempty"`
}

type RevokeKey struct {
	Key string `json:"key"`
}

type Challenge struct {
	Value string `json:"value"`
}

type Statement struct {
	Server string    `json:"server"`
	Key    string    `json:"key"`
	Host   string    `json:"host"`
	At     time.Time `json:"at"`
	Value  string    `json:"value"`
}

type Signed struct {
	Statement string `json:"statement"`
	Signature []byte `json:"signature"`
	Replaces  string `json:"replaces"`
}

func (s Signed) Message() []byte { return []byte(signedFor + s.Statement) }

func CheckMessage(statement string) []byte { return []byte(checkSignedFor + statement) }

func Fingerprint(public []byte) string {
	sum := sha256.Sum256(public)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

type Join struct {
	Name  string       `json:"name"`
	First ledger.Event `json:"first"`
	Does  string       `json:"does,omitempty"`
}

type Lead struct {
	Host int64  `json:"host"`
	Term uint64 `json:"term"`
}

type Head struct {
	Sequence uint64 `json:"sequence"`
	Hash     string `json:"hash"`
}

func Origin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("it is not the address of a server, such as https://HOST")
	}
	ip := net.ParseIP(u.Hostname())
	loopback := strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", errors.New("it must be https, or http on a loopback address")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}
