package cloud_test

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/ledger"
)

const module = "github.com/orbelle/satelle/v2/"

func TestAC10CloudHoldsNoNameOfAStepGateWorkflowOrQueue(t *testing.T) {
	t.Parallel()
	names := map[string]string{"step": "", "gate": "", "workflow": "", "queue": ""}
	files, err := filepath.Glob("../engine/testdata/factory/*.toml")
	if err != nil || len(files) == 0 {
		t.Fatal("there are no workflows to take names from")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`(?m)^(?:\[(?:steps|gates|queues)\.([\w-]+)\]|name = "([\w-]+)")`).FindAllStringSubmatch(string(data), -1) {
			names[m[1]+m[2]] = file
		}
	}
	if len(names) < 30 {
		t.Fatalf("only %d names were found: %v", len(names), slices.Sorted(maps.Keys(names)))
	}
	for _, standard := range []string{"code", "scope", "security"} {
		delete(names, standard)
	}
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if from, found := names[strings.Trim(lit.Value, "\"`")]; found {
					t.Errorf("AC10: %s holds %s, a name of %s", path, lit.Value, from)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheServicesUseNothingOfTheOldServerNorTheHost(t *testing.T) {
	t.Parallel()
	for program, never := range map[string][]string{
		"satelle-server": {"cloud/machine"}, "satelle-hub": {"cloud/web", "cloud/oidc", "cloud/pages"}, "satelle": {"cloud/store", "cloud/web", "cloud/machine", "cloud/service"},
	} {
		out, err := exec.Command("go", "list", "-deps", module+"cmd/"+program).Output()
		if err != nil {
			t.Fatal(err)
		}
		never = append(never, "server", "hub", "factory", "kernel", "frame", "policy", "pool", "intake", "observe")
		if program != "satelle" {
			never = append(never, "host")
		}
		for line := range strings.Lines(string(out)) {
			path := strings.TrimPrefix(strings.TrimSpace(line), module)
			for _, n := range never {
				if path == n || strings.HasPrefix(path, n+"/") {
					t.Errorf("%s is built from %s", program, path)
				}
			}
		}
	}
}

func TestAC9TheHubHoldsNoNameOfAStepGateWorkflowOrQueue(t *testing.T) {
	t.Parallel()
	read := 0
	for _, dir := range []string{"store", "machine", "../cmd/satelle-hub"} {
		files, err := filepath.Glob(dir + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			read++
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if _, ok := n.(*ast.ImportSpec); ok {
					return false
				}
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if name := regexp.MustCompile(`(?i)\b(step|gate|workflow|queue|story|engine)s?\b`).FindString(lit.Value); name != "" {
						t.Errorf("AC9: %s holds %s", path, name)
					}
				}
				return true
			})
		}
	}
	if read < 5 {
		t.Fatalf("only %d files were read", read)
	}
}

func TestAC1AMachineIsCalledByItsNameAndByItsNumberOnlyWhenTwoShareIt(t *testing.T) {
	t.Parallel()
	nut, mac := cloud.Host{ID: 1, Machine: "nut"}, cloud.Host{ID: 2, Machine: "mac"}
	one, two := []cloud.Host{nut, mac}, []cloud.Host{nut, mac, {ID: 3, Machine: "nut"}}
	for _, c := range []struct{ got, want string }{
		{cloud.NameOf(one, nut.ID), "nut"},
		{cloud.NameOf(two, nut.ID), "nut (machine 1)"},
		{cloud.NameOf(two, mac.ID), "mac"},
		{cloud.NameOf(one, 7), "machine 7"},
		{cloud.Called("nut (host 1)", one), "nut"},
		{cloud.Called("nut (host 1)", two), "nut (machine 1)"},
		{cloud.Called("nut (host 9)", one), "nut (machine 9)"},
		{cloud.Called("host 2", two), "mac"},
		{cloud.Called("host 3", two), "nut (machine 3)"},
		{cloud.Called("host 7", one), "machine 7"},
		{cloud.Called("nut", two), "nut"},
		{cloud.Called("desk", one), "desk"},
		{cloud.Called("web", nil), "web"},
	} {
		if c.got != c.want {
			t.Errorf("a machine is called %q and not %q", c.got, c.want)
		}
	}
}

func TestAC4TheProtocolKeepsItsWords(t *testing.T) {
	t.Parallel()
	h := cloud.Host{ID: 7, Machine: "nut"}
	if cloud.HostsPath != "/v1/hosts" || h.Worker() != "host 7" || h.Name() != "nut (host 7)" {
		t.Errorf("the words are %q, %q and %q", cloud.HostsPath, h.Worker(), h.Name())
	}
	for _, c := range []struct {
		value any
		keys  []string
	}{
		{h, []string{"id", "machine", "signed_in_as", "seen", "prime", "this", "handed_back", "version", "agents", "gone", "serves"}},
		{cloud.Lease{Host: 7}, []string{"host"}},
		{cloud.Naming{}, []string{"term", "prime", "yield", "milliseconds", "head", "hosts"}},
		{cloud.Statement{}, []string{"server", "key", "host", "at", "value"}},
	} {
		data, err := json.Marshal(c.value)
		if err != nil {
			t.Fatal(err)
		}
		var said map[string]any
		if err := json.Unmarshal(data, &said); err != nil {
			t.Fatal(err)
		}
		slices.Sort(c.keys)
		if got := slices.Sorted(maps.Keys(said)); !slices.Equal(got, c.keys) {
			t.Errorf("%T has the keys %q and not %q", c.value, got, c.keys)
		}
	}
}

func TestAMachineIsNumberedOnlyWhenItsNameIsSharedAC5(t *testing.T) {
	t.Parallel()
	hosts := []cloud.Host{{ID: 4, Machine: "nut"}, {ID: 7, Machine: "attic"}, {ID: 9, Machine: "nut"}}
	for id, want := range map[int64]string{4: "nut (machine 4)", 7: "attic", 9: "nut (machine 9)", 11: "machine 11"} {
		if got := cloud.NameOf(hosts, id); got != want {
			t.Errorf("AC5: machine %d is called %q, and not %q", id, got, want)
		}
	}
}

func TestAC4TheMeansAreThePageAnAIClientOrTheTerminal(t *testing.T) {
	for _, c := range []struct{ kind, host, want string }{
		{ledger.KindPerson, cloud.Web, "the page"},
		{ledger.KindPerson, "nut", "the terminal"},
		{ledger.KindAgent, "nut", "an AI client"},
		{ledger.KindAgent, cloud.Web, "an AI client"},
		{ledger.KindSatelle, "nut", "a script"},
	} {
		if got := cloud.Means(c.kind, c.host); got != c.want {
			t.Errorf("%+v gives %q", c, got)
		}
	}
}

func calls(machine, given string) (h cloud.Host) {
	h.Machine = machine
	if given != "" {
		h.Offer, _ = offers.Write(offers.Offer{Short: given})
	}
	return h
}

func short(t *testing.T, hosts []cloud.Host, want ...string) {
	t.Helper()
	for i := range hosts {
		if hosts[i].ID == 0 {
			hosts[i].ID = int64(i + 1)
		}
	}
	shorts, seen := cloud.Shorts(hosts), map[string]bool{}
	for i, h := range hosts {
		got := shorts[h.ID]
		if got != want[i] || h.Machine != "" && cloud.Short(h.Name(), hosts) != got || cloud.Short(h.Worker(), hosts) != got {
			t.Errorf("machine %d, %q, has the short name %q, and not %q", h.ID, h.Machine, got, want[i])
		}
		if seen[got] {
			t.Errorf("two machines are called %q", got)
		}
		seen[got] = true
	}
}

func TestAMachineIsCalledByItsAliasOrElseByItsNumber(t *testing.T) {
	t.Parallel()
	box := calls("corner-shop-box-three--abcdefghij-01234", "")
	box.ID = 53
	short(t, []cloud.Host{box}, "m53")
	short(t, []cloud.Host{calls("corner-shop-home", ""), calls("corner-shop-far", "far"), box, {}}, "m1", "far", "m53", "m4")
	for _, c := range []struct {
		host cloud.Host
		want string
	}{
		{calls("omarchy-ann-home", ""), "home"},
		{calls("nut", ""), "nut"},
		{calls("omarchy-ann-home", "desk"), "desk"},
	} {
		if got := cloud.Shorts([]cloud.Host{c.host})[0]; got != c.want {
			t.Errorf("%q, which is not connected, is called %q, and not %q", c.host.Machine, got, c.want)
		}
	}
	if got := cloud.Short("desk", []cloud.Host{box}); got != "desk" {
		t.Errorf("a machine that is not listed is called %q", got)
	}
}

func TestNoTwoMachinesAreShownWithTheSameName(t *testing.T) {
	t.Parallel()
	short(t, []cloud.Host{calls("a-one", "x"), calls("a-two", "x"), calls("a-three", "")}, "a-one", "a-two", "m3")
	short(t, []cloud.Host{calls("a-one", "m2"), calls("a-two", "")}, "m2", "a-two")
	short(t, []cloud.Host{calls("a-one", "a-two"), calls("a-two", "")}, "a-two", "m2")
	short(t, []cloud.Host{calls("one", "x"), calls("two", "x"), calls("three", "one")}, "one", "two", "three")
	short(t, []cloud.Host{calls("nut", ""), calls("nut", ""), calls("mac", "")}, "m1", "m2", "m3")
	short(t, []cloud.Host{calls("nut", "m2"), calls("nut", "")}, "m2", "nut (machine 2)")
}

func TestAnActNamesAttachmentsOnlyWhereAPersonAddsThem(t *testing.T) {
	t.Parallel()
	door := ledger.Attachment{Name: "the door.png", Type: "image/png", Size: 3, SHA256: strings.Repeat("0a", 32)}
	id := "act_" + strings.Repeat("0a", 16)
	for _, c := range []struct {
		act   cloud.Act
		whole bool
	}{
		{cloud.Act{ID: id, What: cloud.ActReply, About: "sto_1", For: 7, Answer: "done"}, true},
		{cloud.Act{ID: id, What: cloud.ActAnswer, About: "sto_1", For: 7, Answer: cloud.Yes}, true},
		{cloud.Act{ID: id, What: cloud.ActTell, About: "sto_1", Reason: "look"}, true},
		{cloud.Act{ID: id, What: cloud.ActRequest, Story: &cloud.Story{Text: "a door"}}, true},
		{cloud.Act{ID: id, What: cloud.ActMove, About: "sto_1", For: 7, To: "code"}, false},
		{cloud.Act{ID: id, What: cloud.ActTalk, About: "sto_1", Reason: "look"}, false},
		{cloud.Act{ID: id, What: cloud.ActHold, About: "sto_1", Reason: "wait"}, false},
	} {
		if !c.act.Whole() {
			t.Fatalf("%s is not whole without attachments", c.act.What)
		}
		plain, err := json.Marshal(c.act)
		if err != nil || strings.Contains(string(plain), "attachments") {
			t.Errorf("%s without attachments is sent as %s %v", c.act.What, plain, err)
		}
		c.act.Attachments = []ledger.Attachment{door}
		if c.act.Whole() != c.whole {
			t.Errorf("%s with an attachment is whole: %t", c.act.What, !c.whole)
		}
		c.act.Attachments = []ledger.Attachment{door, {Name: "a/b"}}
		if c.act.Whole() {
			t.Errorf("%s names an attachment that cannot stand", c.act.What)
		}
	}
	away := cloud.Act{ID: id, What: cloud.ActDetach, About: "sto_1", For: 7, At: door.Name}
	if !away.Whole() {
		t.Error("an attachment cannot be taken away")
	}
	for _, lacks := range []func(*cloud.Act){func(a *cloud.Act) { a.About = "" }, func(a *cloud.Act) { a.For = 0 }, func(a *cloud.Act) { a.At = "" }} {
		a := away
		if lacks(&a); a.Whole() {
			t.Errorf("%+v takes an attachment away", a)
		}
	}
}

func TestAnActIsTakenOnlyWithWhatItsKindMustHold(t *testing.T) {
	t.Parallel()
	about, since, to := func(a *cloud.Act) { a.About = "" }, func(a *cloud.Act) { a.For = 0 }, func(a *cloud.Act) { a.To = "" }
	at, answer, reason := func(a *cloud.Act) { a.At = "" }, func(a *cloud.Act) { a.Answer = "" }, func(a *cloud.Act) { a.Reason = "" }
	blank, story, code := func(a *cloud.Act) { a.Reason = " " }, func(a *cloud.Act) { a.Story = nil }, func(a *cloud.Act) { a.Code = nil }
	named, dated := func(a *cloud.Act) { a.About = "sto_1" }, func(a *cloud.Act) { a.For = 7 }
	untitled := func(a *cloud.Act) { a.Story = &cloud.Story{Title: " ", Text: "a door"} }
	other := func(a *cloud.Act) { a.To = "other" }
	commit := cloud.Code{Repository: "north", Branch: "lamp", Commit: "abc"}
	door := cloud.Story{Title: "a door", Text: "of oak"}
	type lacks []func(*cloud.Act)
	id := "act_" + strings.Repeat("0a", 16)
	for _, c := range []struct {
		act   cloud.Act
		lacks lacks
	}{
		{cloud.Act{What: cloud.ActMove, About: "sto_1", For: 7, To: "there"}, lacks{about, since, to}},
		{cloud.Act{What: cloud.ActAnswer, About: "sto_1", For: 7, Answer: cloud.No}, lacks{about, since, answer, func(a *cloud.Act) { a.Answer = "maybe" }}},
		{cloud.Act{What: cloud.ActReply, About: "sto_1", For: 7, Answer: "1"}, lacks{about, since, answer}},
		{cloud.Act{What: cloud.ActTakeBack, About: "sto_1", For: 7}, lacks{about, since}},
		{cloud.Act{What: cloud.ActStart, About: "post"}, lacks{about}},
		{cloud.Act{What: cloud.ActNew, Story: &cloud.Story{}}, lacks{story, named, dated}},
		{cloud.Act{What: cloud.ActRequest, Story: &door, Code: &commit}, lacks{story, named, dated, func(a *cloud.Act) { a.Story = &cloud.Story{Title: "a door", Text: " "} }, func(a *cloud.Act) { a.Code = &cloud.Code{Repository: "north", Branch: "lamp"} }}},
		{cloud.Act{What: cloud.ActChange, About: "sto_1", For: 7, Story: &door}, lacks{about, since, story}},
		{cloud.Act{What: cloud.ActSchedule, About: "night", To: cloud.ScheduleStart}, lacks{about, to, other}},
		{cloud.Act{What: cloud.ActSchedule, About: "night", To: cloud.ScheduleHold, Reason: "wait"}, lacks{about, reason}},
		{cloud.Act{What: cloud.ActSchedule, About: "night", To: cloud.ScheduleUnhold}, lacks{about}},
		{cloud.Act{What: cloud.ActSetting, About: "running", Reason: "more", Settings: []cloud.Setting{{Key: "most", To: "3"}}}, lacks{about, blank, func(a *cloud.Act) { a.Settings = nil }, func(a *cloud.Act) { a.Settings = []cloud.Setting{{To: "3"}} }}},
		{cloud.Act{What: cloud.ActHold, About: "sto_1", Reason: "wait"}, lacks{about, reason}},
		{cloud.Act{What: cloud.ActUnhold, About: "sto_1"}, lacks{about}},
		{cloud.Act{What: cloud.ActMessage, About: "sto_1", Reason: "look"}, lacks{about, blank}},
		{cloud.Act{What: cloud.ActTell, About: "sto_1", Reason: "look"}, lacks{about, blank}},
		{cloud.Act{What: cloud.ActContributor, About: "sto_1", At: "bo", To: cloud.ContributorAdd}, lacks{about, at, to, other}},
		{cloud.Act{What: cloud.ActContributor, About: "sto_1", At: "bo", To: cloud.ContributorOut}, lacks{about, at}},
		{cloud.Act{What: cloud.ActTalk, About: "sto_1", Reason: "look"}, lacks{about, blank}},
		{cloud.Act{What: cloud.ActWording, About: "sto_1", For: 7, To: "1", Story: &door}, lacks{about, since, to, story, untitled}},
		{cloud.Act{What: cloud.ActRaise, About: "sto_1", For: 7, To: "1"}, lacks{about, since, to}},
		{cloud.Act{What: cloud.ActHandIn, About: "req_1", Code: &commit}, lacks{about, code, func(a *cloud.Act) { a.Story = &door }}},
		{cloud.Act{What: cloud.ActTake, About: cloud.AboutProcess, Items: []string{"req_1"}}, lacks{about, named, func(a *cloud.Act) { a.Items = nil }, func(a *cloud.Act) { a.Items = []string{"req_1", ""} }}},
		{cloud.Act{What: cloud.ActDecline, About: "req_1", Reason: "no"}, lacks{about, blank}},
		{cloud.Act{What: cloud.ActDetach, About: "sto_1", For: 7, At: "a.png"}, lacks{about, since, at}},
	} {
		c.act.ID = id
		if !c.act.Whole() {
			t.Errorf("%+v is refused", c.act)
		}
		for i, lack := range append(c.lacks, func(a *cloud.Act) { a.ID = "act_1" }, func(a *cloud.Act) { a.Reason = "a\x00" }) {
			a := c.act
			if lack(&a); a.Whole() {
				t.Errorf("%s is taken without what it must hold, in case %d: %+v", a.What, i, a)
			}
		}
		if c.act.What != cloud.ActRequest && c.act.What != cloud.ActHandIn {
			if c.act.Code = &commit; c.act.Whole() {
				t.Errorf("%s is taken with a commit", c.act.What)
			}
		}
	}
	for _, what := range []string{cloud.ActMember, cloud.ActAlert, cloud.ActMail, cloud.ActLetter, cloud.ActHeard, cloud.ActCarried, cloud.ActSlack, cloud.ActGitHub, cloud.ActMachine, cloud.ActKey, cloud.ActIssue, "burn"} {
		for _, a := range []cloud.Act{
			{About: "sto_1", For: 7, To: "there", At: "here", Answer: cloud.Yes, Reason: "because"},
			{Story: &door},
		} {
			if a.ID, a.What = id, what; a.Whole() {
				t.Errorf("a person sends the act %s", what)
			}
		}
	}
}

func TestTheAnswerToAMachineReadsBackAsItWasGiven(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 25, 10, 0, 0, 500, time.UTC)
	one := cloud.Host{ID: 7, Machine: `a "b" <c> & é`, Signed: cloud.ByKey, ForWork: true, Seen: at, Prime: true, This: true, HandedBack: true, Aside: []cloud.Aside{{File: "<&>", Events: 2}}, Version: "v2 <&>",
		Agents: []cloud.Agent{{Name: "scribe", State: cloud.AtLimit, Until: at}}, Principal: "ann", Gone: true, Serves: true, Does: "work", Chose: "lead", Manages: true, Attachments: true,
		Offer: offertest.Of(`{"items":2,"why":"<b> & \u003c é"}`)}
	bare := cloud.Host{ID: 8, Seen: at}
	full := cloud.Naming{Term: 3, Prime: true, Yield: true, Milliseconds: 9, Head: cloud.Head{Sequence: 4, Hash: "h"}, Hosts: []cloud.Host{one, bare}, Leases: []cloud.Lease{{ID: 1, Host: 7}},
		Acts: []cloud.Act{{ID: "act_1"}}, Orders: []cloud.Order{{ID: "run_1"}}, Commands: []cloud.Command{{ID: "cmd_1"}}, Sessions: []cloud.SessionAnswer{{N: 1, ID: "one", Kept: true}, {N: 2, Why: "<no>"}}, Left: []cloud.Host{bare, one}, Others: true}
	for _, given := range []any{one, full} {
		for v, i := reflect.ValueOf(given), 0; i < v.NumField(); i++ {
			if v.Type().Field(i).Tag.Get("json") != "-" && v.Field(i).IsZero() {
				t.Errorf("%s of %s is not given here", v.Type().Field(i).Name, v.Type())
			}
		}
	}
	told := full
	told.Told = map[int64][]byte{}
	for _, h := range full.Hosts {
		text, err := h.Told()
		if err != nil {
			t.Fatal(err)
		}
		told.Told[h.ID] = text
	}
	for name, n := range map[string]cloud.Naming{"every field": full, "texts that are kept": told, "no machine": {Hosts: []cloud.Host{}}} {
		before, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		now, err := n.Append([]byte("x"))
		if err != nil || !json.Valid(now[1:]) {
			t.Fatalf("%s: %v\n%s", name, err, now)
		}
		var want, got any
		if err := errors.Join(json.Unmarshal(before, &want), json.Unmarshal(now[1:], &got)); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: a machine reads %v, and before it read %v: %v", name, got, want, err)
		}
	}
}

func answers(h cloud.Host) map[string]any {
	said := map[string]any{"Cannot": h.Cannot(), "Stopped": h.Stopped(), "Making": h.Making(), "Turn": h.Turn(), "Given": h.Given(), "Waits": h.Waits(), "Nowhere": h.Nowhere(),
		"Check": h.Check(), "Lacks": h.Lacks(), "Load": h.Load(), "Type": h.Type(), "Tags": h.Tags(), "MaxStories": h.MaxStories(), "CanRun": h.CanRun(), "LastResort": h.LastResort(),
		"Full": h.Full(), "Room": h.Room(), "Places": h.Places(), "TakesLess": h.TakesLess(), "HeldBack": h.HeldBack(), "SessionHeard": h.SessionHeard(), "Runs": h.Runs()}
	if l := h.Load(); l != nil && l.Fewer != nil {
		until := l.Fewer.Until
		said["HeldBack"] = strings.ReplaceAll(h.HeldBack(), until.Local().Format(time.RFC3339), until.UTC().Format(time.RFC3339))
	}
	number, most, limit, ok := h.Takes()
	said["Takes"] = []any{number, most, limit, ok}
	return said
}

func otherReleases(t *testing.T) map[string]cloud.Host {
	t.Helper()
	text, err := os.ReadFile("offers/testdata/offer.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole map[string]any
	if err := json.Unmarshal(text, &whole); err != nil {
		t.Fatal(err)
	}
	says := func(offer string) cloud.Host {
		return cloud.Host{ID: 7, Machine: "box", Prime: true, Serves: true, Seen: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC), Version: "v1", Offer: offertest.Of(offer)}
	}
	changed := func(change func(offer map[string]any)) cloud.Host {
		offer := maps.Clone(whole)
		change(offer)
		text, err := json.Marshal(offer)
		if err != nil {
			t.Fatal(err)
		}
		return says(string(text))
	}
	of := func(text string, change func(h *cloud.Host)) cloud.Host {
		h := says(text)
		change(&h)
		return h
	}
	all := map[string]cloud.Host{
		"every field":                                   says(string(text)),
		"every field, of a machine that is gone":        of(string(text), func(h *cloud.Host) { h.Gone = true }),
		"every field, of a machine that does not serve": of(string(text), func(h *cloud.Host) { h.Serves = false }),
		"every field, of a machine that does not lead":  of(string(text), func(h *cloud.Host) { h.Prime = false }),
		"every field, of a machine that only watches":   of(string(text), func(h *cloud.Host) { h.Does = "watch" }),
		"fields that nobody knows, at the top and inside": changed(func(o map[string]any) {
			o["weather"], o["load"] = []any{"rain"}, map[string]any{"number": 1, "most": 3, "by": "cpu", "why": "busy", "moon": "full"}
		}),
		"a limit that an earlier release named": says(`{"items":2,"full":"no memory is free","pressed":"memory full avg60","load":{"number":2,"most":3,"why":"calm"}}`),
		"a place less than it has":              says(`{"items":2,"load":{"number":2,"most":3,"by":"io some avg60","why":"busy"}}`),
		"all places, as they change":            says(`{"items":3,"load":{"number":3,"most":3,"dynamic":true,"why":"calm","measures":[{"name":"cpu","value":4}]}}`),
		"names in another case":                 says(`{"Items":4,"MAX_STORIES":3,"Short":"nut"}`),
		"work as a last resort":                 says(`{"items":1,"can_run":["work"]}`),
		"no field":                              says(`{}`),
		"null":                                  says(`null`),
		"nothing":                               says(``),
	}
	for name := range whole {
		all["no "+name] = changed(func(o map[string]any) { delete(o, name) })
	}
	return all
}

func answersNow(t *testing.T) map[string]map[string]any {
	t.Helper()
	asked := otherReleases(t)
	usual := answers(asked["every field"])
	now := map[string]map[string]any{}
	for name, h := range asked {
		now[name] = answers(h)
		if name != "every field" {
			maps.DeleteFunc(now[name], func(question string, answer any) bool { return reflect.DeepEqual(answer, usual[question]) })
		}
	}
	text, err := json.Marshal(now)
	if err != nil {
		t.Fatal(err)
	}
	now = nil
	if err := json.Unmarshal(text, &now); err != nil {
		t.Fatal(err)
	}
	return now
}

func TestAnOfferOfAnotherReleaseIsAnsweredAsBefore(t *testing.T) {
	t.Parallel()
	text, err := os.ReadFile("testdata/offers.json")
	if err != nil {
		t.Fatal(err)
	}
	var before map[string]map[string]any
	if err := json.Unmarshal(text, &before); err != nil {
		t.Fatal(err)
	}
	now := answersNow(t)
	for name, was := range before {
		if !reflect.DeepEqual(now[name], was) {
			t.Errorf("an offer with %s is answered with %v, and was with %v", name, now[name], was)
		}
	}
	if len(now) != len(before) {
		t.Errorf("%d offers are asked, and %d were", len(now), len(before))
	}
}

func TestAnOfferIsDecodedOnceForAllItsQuestions(t *testing.T) {
	t.Parallel()
	var h cloud.Host
	if err := json.Unmarshal([]byte(`{"serves":true,"offer":{"items":2,"load":{"number":1},"check":{"state":"passed"},"runs":{"version":"2"}}}`), &h); err != nil {
		t.Fatal(err)
	}
	other := h
	load, check, runs := h.Load(), h.Check(), h.Runs()
	if load == nil || check == nil || runs == nil {
		t.Fatalf("the offer is read as %+v, %+v and %+v", load, check, runs)
	}
	for _, again := range []cloud.Host{h, other} {
		if again.Load() != load || again.Check() != check || again.Runs() != runs {
			t.Error("an offer is decoded anew for a question")
		}
	}
}
