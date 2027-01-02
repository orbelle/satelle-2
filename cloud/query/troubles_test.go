package query_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

func hostWith(id int64, name, offer string, agents ...cloud.Agent) cloud.Host {
	return cloud.Host{ID: id, Machine: name, This: id == 1, Prime: id == 1, Serves: true, Seen: noon, Offer: offertest.Of(offer), Agents: agents}
}

func scribe(fallback, state string) cloud.Agent {
	a := cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", Fallback: fallback, State: state}
	if state == cloud.AtLimit {
		a.Until = noon.Add(time.Hour)
	}
	return a
}

func finder(hosts ...cloud.Host) query.Finder {
	f := facts(story("sto_a", "open", time.Hour), story("sto_b", "open", time.Hour), story("sto_c", "open", time.Hour))
	f.Applied.Sets["v"].Workflows["way"].Steps["open"] = engine.Step{Agent: "scribe"}
	return query.Finder{Applied: f.Applied, State: f.State, Hosts: hosts, At: noon}
}

func waiting(agent string, ids ...string) (due []engine.Action) {
	for _, id := range ids {
		due = append(due, engine.Action{Item: id, Step: "open", Kind: engine.KindAgent, Agent: agent, Attempt: 1})
	}
	return due
}

func TestEachKindOfTroubleIsAnActionWithItsKindAndForWhomItIs(t *testing.T) {
	t.Parallel()
	const has, lacks = `{"items":2,"has":["tool quill"]}`, `{"items":2,"lacks":{"tool quill":"it is not installed"}}`
	desk := hostWith(1, "desk", has)
	gone, idle := hostWith(2, "nut", has), hostWith(2, "nut", has)
	gone.Gone, gone.Serves, idle.Serves = true, false, false
	off := gone
	off.Offer = offertest.Of(`{"stops":true}`)
	scribes := func(agents ...cloud.Agent) cloud.Host { return hostWith(1, "desk", has, agents...) }
	clerk := cloud.Agent{Name: "clerk", Program: "pen", Model: "steel", State: cloud.Working}
	signedOut := scribe("clerk", cloud.Failing)
	signedOut.Reason = "You are not logged into the shop."
	written := func(reason string) func(*query.Finder) {
		return func(f *query.Finder) {
			f.State.Items["sto_a"].Messages = []engine.Message{{ID: 7, State: engine.MessageWaits, Reason: reason, Stood: noon.Add(-time.Hour)}}
		}
	}
	still := func(id string, late bool) engine.Still {
		return engine.Still{ID: id, Step: "open", Since: noon.Add(-2 * time.Hour), MovedBy: engine.MovedBy{Says: "it waits for sto_x"}, Late: late}
	}
	moved := func(s engine.Still, by string, commands ...string) engine.Still {
		for _, command := range commands {
			s.Moves = append(s.Moves, engine.NextMove{Command: command, By: by})
		}
		return s
	}
	stops := func(late engine.Still, all ...engine.Stop) func(*query.Finder) {
		return func(f *query.Finder) {
			for _, s := range all {
				for i := range s.Items {
					s.Items[i].Nothing = true
					f.Progress.Items = append(f.Progress.Items, s.Items[i])
				}
			}
			f.Progress.Stops = all
			if late.ID != "" {
				f.Progress.Items = append(f.Progress.Items, late)
			}
		}
	}
	const room = `{"measure":"swap","why":"swap is 60% and the most is 50%"},{"measure":"memory disk /tmp","why":"it is full"}`
	roleless := func(how string) cloud.Host {
		return hostWith(1, "desk", `{"items":2,"roleless":[{"program":"claude","checkout":"/shop",`+how+`}]}`)
	}
	held := func(by, more string) string { return `{"items":2,"load":{"held":[` + by + `]` + more + `}}` }
	for name, c := range map[string]struct {
		hosts   []cloud.Host
		change  func(*query.Finder)
		nowhere map[string]query.Nowhere
		due     []engine.Action
		want    string
		follows string
		reason  string
	}{
		"nothing is wrong":              {hosts: []cloud.Host{desk}, want: ""},
		"a machine does not answer":     {hosts: []cloud.Host{desk, gone}, want: "limit orchestrator m2: no answer []"},
		"a machine was switched off":    {hosts: []cloud.Host{desk, off}, want: ""},
		"a serve does not run":          {hosts: []cloud.Host{desk, idle}, want: "limit orchestrator m2: not serving []"},
		"a machine cannot work":         {hosts: []cloud.Host{desk, hostWith(2, "nut", `{"cannot":"the commit is away"}`)}, want: "limit orchestrator m2: cannot work []"},
		"no machine takes work":         {hosts: []cloud.Host{hostWith(1, "desk", `{"cannot":"the commit is away"}`)}, due: waiting("", "sto_a"), want: "blocker orchestrator m1: cannot work [sto_a]"},
		"a tool that no work waits for": {hosts: []cloud.Host{hostWith(1, "desk", lacks)}, want: "limit orchestrator tool quill: missing []"},
		"a tool that work waits for":    {hosts: []cloud.Host{hostWith(1, "desk", lacks)}, nowhere: map[string]query.Nowhere{"sto_a": {Needs: []string{"tool quill"}}}, want: "blocker orchestrator tool quill: missing [sto_a]"},
		"a sign-in": {hosts: []cloud.Host{hostWith(1, "desk", `{"lacks":{"secret ONE":"it is old"}}`)}, change: func(f *query.Finder) {
			f.Applied.Sets["v"].Workflows["way"].Steps["shut"] = engine.Step{Command: "shut", Secrets: []string{"ONE"}}
		}, want: "limit orchestrator secret ONE: missing []"},
		"a limit with a fallback":                                      {hosts: []cloud.Host{scribes(scribe("clerk", cloud.AtLimit), clerk)}, due: waiting("scribe", "sto_a"), want: "limit nobody scribe: at its limit []"},
		"a limit with no fallback":                                     {hosts: []cloud.Host{scribes(scribe("", cloud.AtLimit))}, due: waiting("scribe", "sto_a"), want: "blocker nobody scribe: at its limit [sto_a]"},
		"a limit that nothing waits for":                               {hosts: []cloud.Host{scribes(scribe("", cloud.AtLimit))}, want: "limit nobody scribe: at its limit []"},
		"an agent that fails":                                          {hosts: []cloud.Host{scribes(scribe("", cloud.Failing))}, due: waiting("scribe", "sto_b", "sto_a"), want: "blocker orchestrator scribe: unreachable [sto_a sto_b]"},
		"an agent that is signed out where its fallback works":         {hosts: []cloud.Host{scribes(signedOut, clerk)}, due: waiting("scribe", "sto_a"), want: "limit orchestrator scribe: unreachable []"},
		"an agent that fails otherwise where its fallback works":       {hosts: []cloud.Host{scribes(scribe("clerk", cloud.Failing), clerk)}, due: waiting("scribe", "sto_a"), want: "limit orchestrator scribe: unreachable []"},
		"an agent that is signed out where its fallback does not work": {hosts: []cloud.Host{scribes(signedOut), hostWith(2, "nut", has, clerk)}, due: waiting("scribe", "sto_a"), want: "blocker orchestrator scribe: unreachable [sto_a]"},
		"an agent that fails unneeded":                                 {hosts: []cloud.Host{scribes(scribe("", cloud.Failing))}, want: "limit orchestrator scribe: unreachable []"},
		"a shortage of room":                                           {hosts: []cloud.Host{hostWith(1, "desk", `{"items":2,"room":{"items":3,"since":"2026-12-24T11:00:00Z","full":[1]}}`)}, want: "limit nobody short of room []"},
		"a machine short of memory":                                    {hosts: []cloud.Host{desk, hostWith(2, "nut", `{"items":2,"load":{"number":2,"most":2,"short":{"measure":"free memory","why":"free memory is 7% and the least is 10%","since":"2026-12-24T11:00:00Z"}}}`)}, due: waiting("", "sto_a"), want: "limit orchestrator m2: short of memory []"},
		"a machine out of swap":                                        {hosts: []cloud.Host{desk, hostWith(2, "nut", held(room, ""))}, want: "limit orchestrator m2: held back by swap and held back by memory disk /tmp []"},
		"a machine short of memory and of room":                        {hosts: []cloud.Host{desk, hostWith(2, "nut", held(room, `,"short":{"why":"it is so"}`))}, want: "limit orchestrator m2: short of memory and held back by swap and held back by memory disk /tmp []"},
		"a machine held back by its load":                              {hosts: []cloud.Host{desk, hostWith(2, "nut", held(`{"measure":"load","why":"it is so"}`, ""))}, want: ""},
		"a step that no machine can do":                                {hosts: []cloud.Host{desk}, nowhere: map[string]query.Nowhere{"sto_a": {Why: "it only reads"}}, want: "blocker orchestrator Title of sto_a: cannot be done [sto_a]"},
		"a full step": {hosts: []cloud.Host{desk}, change: func(f *query.Finder) {
			f.Full = &engine.Full{Step: "open", Reason: "12 of 12", Waits: []string{"sto_b"}}
		}, want: "limit orchestrator open: full [sto_b]"},
		"an item that nothing moves": {hosts: []cloud.Host{desk}, change: stops(engine.Still{}, engine.Stop{Kind: engine.StopNothing, ID: "sto_a", Items: []engine.Still{still("sto_a", true)}}), want: "limit orchestrator sto_a: nothing moves it [sto_a]",
			follows: "sto_a is at open: it waits for sto_x, and it has come no nearer to its end since 24 Dec 10:00 UTC"},
		"items that wait for the same": {hosts: []cloud.Host{desk}, change: stops(engine.Still{}, engine.Stop{Kind: engine.StopItem, ID: "sto_x", Items: []engine.Still{moved(still("sto_b", false), engine.Orchestrator, "satelle unhold sto_x"), moved(still("sto_a", true), engine.Orchestrator, "satelle unhold sto_x")}}), want: "limit orchestrator sto_x: others wait for it, and it does not go on [sto_a sto_b]",
			follows: "next: satelle unhold sto_x; sto_b is at open: it waits for sto_x; sto_a is at open: it waits for sto_x, and it has come no nearer to its end since 24 Dec 10:00 UTC"},
		"items that wait for each other": {hosts: []cloud.Host{desk}, change: stops(engine.Still{}, engine.Stop{Kind: engine.StopCircle, ID: "sto_a", Circle: []string{"sto_a", "sto_b"}, Items: []engine.Still{still("sto_a", false), still("sto_b", false)}}), want: "limit orchestrator sto_a, sto_b: each waits for the other [sto_a sto_b]",
			follows: "sto_a is at open: it waits for sto_x; sto_b is at open: it waits for sto_x"},
		"an item that comes no nearer": {hosts: []cloud.Host{desk}, change: stops(moved(still("sto_c", true), "the operator", "satelle move sto_c shut", "satelle move sto_c done")), want: "limit orchestrator sto_c: no nearer to its end [sto_c]",
			follows: "the orchestrator has no move; the operator can: satelle move sto_c shut, or satelle move sto_c done; sto_c is at open: it waits for sto_x, and it has come no nearer to its end since 24 Dec 10:00 UTC"},
		"an item that is in time":       {hosts: []cloud.Host{desk}, change: stops(still("sto_c", false)), want: ""},
		"a message that goes by itself": {hosts: []cloud.Host{desk}, change: written("5 mails went out"), want: "limit nobody Title of sto_a: not sent [sto_a]"},
		"two sessions that got no brief": {hosts: []cloud.Host{desk, hostWith(2, "nut", `{"items":2,"roleless":[{"program":"claude","checkout":"/shop","install":"satelle claude install brief"},{"program":"agy","checkout":"/shop"}]}`)},
			want: "limit orchestrator claude on m2: a session did not get its role, for its checkout has no hook []; limit orchestrator agy on m2: a session did not get its role, for its brief did not end []"},
		"a session whose checkout has no hook": {hosts: []cloud.Host{roleless(`"install":"satelle claude install brief"`)}, want: "limit orchestrator claude on m1: a session did not get its role, for its checkout has no hook []",
			follows: "satelle claude install brief, run in that checkout, puts the hook there, and satelle brief, run in the session, gives it its role now", reason: "its checkout is /shop"},
		"a session whose brief failed": {hosts: []cloud.Host{roleless(`"fault":"it broke"`)}, want: "limit orchestrator claude on m1: a session did not get its role, for its brief did not end []",
			follows: "It works on without its role. satelle brief, run in the session, gives it its role now", reason: "its checkout is /shop, and satelle brief failed: it broke"},
		"a session whose brief was cut off": {hosts: []cloud.Host{roleless(`"fault":""`)}, want: "limit orchestrator claude on m1: a session did not get its role, for its brief did not end []",
			reason: "its checkout is /shop, and why satelle brief did not end is not known"},
		"a session of a program without a hook": {hosts: []cloud.Host{roleless(`"no_hook":true`)}, want: "limit orchestrator claude on m1: a session did not get its role, for Satelle has no hook for that program []",
			follows: "It works on without its role, and Satelle has no hook to install for claude. satelle brief, run in the session, gives it its role now", reason: "its checkout is /shop"},
		"a message that somebody must let": {hosts: []cloud.Host{desk}, change: written(staff.WaitsSwitchedOff), want: "limit orchestrator Title of sto_a: not sent [sto_a]"},
	} {
		f := finder(c.hosts...)
		if c.change != nil {
			c.change(&f)
		}
		var said []string
		for _, found := range f.Troubles(nil, c.nowhere, c.due) {
			said = append(said, fmt.Sprintf("%s %s %s %v", found.Kind, found.For, found.Title, found.Items))
			if found.Follows == "" || found.Key == "" || c.follows != "" && found.Follows != c.follows || c.reason != "" && found.Reason != c.reason {
				t.Errorf("%s: it does not say what follows, %q, or why, %q: %+v", name, c.follows, c.reason, found)
			}
		}
		if got := strings.Join(said, "; "); got != c.want {
			t.Errorf("%s: it finds %q, and not %q", name, got, c.want)
		}
	}
}

func TestAnAgentThatIsNotInstalledIsNoTroubleWhereItsFallbackStandsIn(t *testing.T) {
	t.Parallel()
	failing := func(reason string) cloud.Agent {
		a := scribe("clerk", cloud.Failing)
		a.Reason = reason
		return a
	}
	absent, signedOut := failing(cloud.NotInstalled("quill")), failing("You are not logged into the shop.")
	clerk := func(state string) cloud.Agent {
		a := cloud.Agent{Name: "clerk", Program: "pen", Model: "steel", State: state}
		if state == cloud.AtLimit {
			a.Until = noon.Add(time.Hour)
		}
		return a
	}
	desk := func(agents ...cloud.Agent) cloud.Host { return hostWith(1, "desk", "{}", agents...) }
	nut := func(agents ...cloud.Agent) cloud.Host { return hostWith(2, "nut", "{}", agents...) }
	unreachable := func(f query.Finder, open []engine.Trouble) []engine.Trouble {
		return slices.DeleteFunc(f.Troubles(open, nil, waiting("scribe", "sto_a")), func(found engine.Trouble) bool { return found.Title != "scribe: unreachable" })
	}
	open := unreachable(finder(desk(signedOut, clerk(cloud.Working)), nut(signedOut, clerk(cloud.Working))), nil)
	if len(open) != 1 || !slices.Equal(open[0].Machines, []string{"desk (host 1)", "nut (host 2)"}) {
		t.Fatalf("an agent that is signed out on two machines is %+v", open)
	}
	for name, c := range map[string]struct {
		hosts []cloud.Host
		want  string
	}{
		"its fallback works on both":         {hosts: []cloud.Host{desk(absent, clerk(cloud.Working)), nut(absent, clerk(cloud.Working))}},
		"its fallback is at its limit":       {hosts: []cloud.Host{desk(absent, clerk(cloud.AtLimit))}},
		"its fallback fails on another":      {hosts: []cloud.Host{desk(absent, clerk(cloud.Working)), nut(absent, clerk(cloud.Failing))}, want: "limit [nut (host 2)] []"},
		"it is signed out on another":        {hosts: []cloud.Host{desk(absent, clerk(cloud.Working)), nut(signedOut, clerk(cloud.Working))}, want: "limit [nut (host 2)] []"},
		"its fallback fails where it is not": {hosts: []cloud.Host{desk(absent, clerk(cloud.Failing))}, want: "blocker [desk (host 1)] [sto_a]"},
	} {
		f := finder(c.hosts...)
		var said []string
		for _, found := range unreachable(f, open) {
			said = append(said, fmt.Sprintf("%s %v %v", found.Kind, found.Machines, found.Items))
		}
		if got := strings.Join(said, "; "); got != c.want {
			t.Errorf("%s: it finds %q, and not %q", name, got, c.want)
		}
		if c.want == "" && f.Stays(open[0]) {
			t.Errorf("%s: the trouble that was open does not end", name)
		}
	}
}

func TestAPrimeWithoutAgentsDoesNotHideThoseOfOtherMachines(t *testing.T) {
	t.Parallel()
	desk, nut := hostWith(1, "desk", "{}"), hostWith(2, "nut", "{}", scribe("", cloud.Failing))
	desk.Agents = []cloud.Agent{}
	all := query.Agents([]cloud.Host{desk, nut}, noon)
	if len(all) != 1 || all[0].Name != "scribe" || all[0].On[0].State != cloud.Unchecked || all[0].On[1].State != cloud.Failing {
		t.Errorf("the agents are %+v", all)
	}
	found := finder(desk, nut).Troubles(nil, nil, nil)
	if len(found) != 1 || found[0].Title != "scribe: unreachable" || !slices.Equal(found[0].Machines, []string{"nut (host 2)"}) {
		t.Errorf("the troubles are %+v", found)
	}
}

func TestAnIssueIsTheTroubleOfTheSameCause(t *testing.T) {
	t.Parallel()
	key := func(key string) engine.Trouble { return engine.Trouble{Key: key} }
	at := func(key string, machine string) engine.Trouble {
		return engine.Trouble{Key: key, Machines: []string{"desk (host 1)", machine}}
	}
	of := func(key string, items ...string) engine.Trouble { return engine.Trouble{Key: key, Items: items} }
	for issue, c := range map[string]struct{ is, another []engine.Trouble }{
		"issue-away-2":          {[]engine.Trouble{key("away-2")}, []engine.Trouble{key("away-21"), at("lacks-tool quill", "nut (host 2)")}},
		"issue-lacks-2":         {[]engine.Trouble{at("lacks-tool quill", "nut (host 2)"), at("lacks-secret ONE", "nut (host 2)")}, []engine.Trouble{at("lacks-tool quill", "attic (host 21)"), key("away-2"), at("limit-scribe quill goose", "nut (host 2)")}},
		"issue-limit-scribe":    {[]engine.Trouble{key("limit-scribe quill goose")}, []engine.Trouble{key("limit-scribes quill goose"), key("fails-scribe quill goose")}},
		"issue-fails-scribe":    {[]engine.Trouble{key("fails-scribe quill goose")}, []engine.Trouble{key("limit-scribe quill goose")}},
		"issue-room":            {[]engine.Trouble{key("room")}, []engine.Trouble{key("full-idea")}},
		"issue-full":            {[]engine.Trouble{key("full-idea")}, []engine.Trouble{key("room")}},
		"issue-step-sto_a":      {[]engine.Trouble{of("step-sto_b", "sto_a", "sto_b"), of("lacks-tool quill", "sto_a")}, []engine.Trouble{of("step-sto_b", "sto_b"), of("full-idea", "sto_a")}},
		"issue-message-7":       {[]engine.Trouble{of("message-7", "sto_a")}, []engine.Trouble{of("message-71", "sto_a")}},
		"issue-queue-press":     {[]engine.Trouble{key("queue-press")}, []engine.Trouble{key("queue-pressed")}},
		"issue-parked-way-shut": {[]engine.Trouble{key("parked-way-shut")}, []engine.Trouble{key("parked-way-shuts")}},
	} {
		for _, found := range c.is {
			if !query.Was(issue, found) {
				t.Errorf("%s did not become %+v", issue, found)
			}
		}
		for _, found := range c.another {
			if query.Was(issue, found) {
				t.Errorf("%s became %+v, which is about something else", issue, found)
			}
		}
	}
}

func TestAToolThatSeveralMachinesLackIsOneActionWithAllThatWaitForIt(t *testing.T) {
	t.Parallel()
	const lacks = `{"items":2,"lacks":{"tool quill":"it is not installed"}}`
	f := finder(hostWith(1, "desk", lacks), hostWith(2, "nut", lacks))
	needs := func(needs ...string) query.Nowhere { return query.Nowhere{Why: "it has not got it", Needs: needs} }
	found := f.Troubles(nil, map[string]query.Nowhere{"sto_b": needs("tool quill"), "sto_a": needs("tool quill", "tool pen")}, nil)
	slices.SortFunc(found, func(a, b engine.Trouble) int { return strings.Compare(a.Key, b.Key) })
	if len(found) != 2 || !slices.Equal(found[0].Items, []string{"sto_a"}) || !slices.Equal(found[1].Items, []string{"sto_a", "sto_b"}) || !slices.Equal(found[1].Machines, []string{"desk (host 1)", "nut (host 2)"}) {
		t.Errorf("two tools that are missing are %+v", found)
	}

	why := func(a, b string) map[string]query.Nowhere {
		return map[string]query.Nowhere{"sto_a": {Why: a}, "sto_b": {Why: b}}
	}
	f = finder(hostWith(1, "desk", `{"items":2}`))
	first := f.Troubles(nil, why("it only reads", "it only reads"), nil)
	if len(first) != 1 || !slices.Equal(first[0].Items, []string{"sto_a", "sto_b"}) {
		t.Fatalf("two steps with one reason are %+v", first)
	}
	if again := f.Troubles(first, why("it only reads now", "it only reads now"), nil); len(again) != 1 || again[0].Key != first[0].Key {
		t.Errorf("in other words it is another one: %+v", again)
	}
	if two := f.Troubles(first, why("it only reads", "it is barred"), nil); len(two) != 2 || two[0].Key == two[1].Key {
		t.Errorf("two steps with two reasons are %+v", two)
	}
}

func TestAWordThatOnlySomeMachinesOfferIsNoTroubleUntilWorkWaitsForIt(t *testing.T) {
	t.Parallel()
	const lacks = `{"items":2,"lacks":{"the word kiln":"no kiln here"}}`
	f := finder(hostWith(1, "desk", lacks), hostWith(2, "nut", lacks))
	if found := f.Troubles(nil, nil, nil); len(found) != 0 {
		t.Errorf("a machine without the word is %+v", found)
	}
	needs := func(why string) query.Nowhere { return query.Nowhere{Why: why, Needs: []string{"the word kiln"}} }
	found := f.Troubles(nil, map[string]query.Nowhere{"sto_a": needs("sto_a needs the word kiln")}, nil)
	if len(found) != 1 || found[0].Kind != engine.KindBlocker || found[0].For != engine.ForOrchestrator || !found[0].Rests || !strings.Contains(found[0].Title, "the word kiln") ||
		!slices.Equal(found[0].Items, []string{"sto_a"}) || found[0].Reason != "sto_a needs the word kiln" {
		t.Fatalf("a story that waits for the word is %+v", found)
	}
	if now := f.Troubles(found, map[string]query.Nowhere{"sto_b": needs("sto_b needs the word kiln")}, nil); len(now) != 1 || now[0].Key != found[0].Key || now[0].Reason != "sto_b needs the word kiln" {
		t.Errorf("once another story waits it is %+v", now)
	}
}

func TestWhatSeveralMachinesReportAlikeIsReadAsOneText(t *testing.T) {
	t.Parallel()
	lacks := func(why string) string {
		return fmt.Sprintf(`{"items":2,"lacks":{"tool quill":%q}}`, why)
	}
	const odd = "quill: exit 1; see box: it is empty"
	f := finder(hostWith(1, "desk", lacks("it is not installed")), hostWith(2, "nut", lacks(odd)), hostWith(3, "attic", lacks("it is not installed")))
	found := f.Troubles(nil, nil, nil)
	if len(found) != 1 {
		t.Fatalf("one tool that is missing is %+v", found)
	}
	if got, want := fmt.Sprintf("%q", query.Reasons(found[0], f.Hosts)), fmt.Sprintf("%q", []query.Reason{{Machines: []string{"m1", "m3"}, Text: "it is not installed"}, {Machines: []string{"m2"}, Text: odd}}); got != want {
		t.Errorf("what three machines report is read as %s, and not %s", got, want)
	}
	found[0].Reason = "It has gone; m2: it is not installed"
	if got, want := fmt.Sprintf("%q", query.Reasons(found[0], f.Hosts)), fmt.Sprintf("%q", []query.Reason{{Text: found[0].Reason}}); got != want {
		t.Errorf("a text that begins with no machine is read as %s, and not whole as %s", got, want)
	}
}

func TestEachKindOfTroubleSaysWhatIsWrongAndWhatMendsIt(t *testing.T) {
	t.Parallel()
	hosts := []cloud.Host{hostWith(1, "desk", "{}"), hostWith(2, "nut", "{}")}
	one, both := []string{"nut (host 2)"}, []string{"desk (host 1)", "nut (host 2)"}
	raised := func(wrong, mends string) engine.Trouble {
		r := engine.Raising{Wrong: wrong, Mends: mends}
		title, reason := r.Words()
		return engine.Trouble{Title: title, Reason: reason, Raised: []engine.Raising{{Wrong: "before"}, r}}
	}
	const itself = "It ends by itself, which is expected at 2026-12-24 12:00 UTC, and "
	for name, c := range map[string]struct {
		trouble      engine.Trouble
		whose        string
		wrong, mends string
	}{
		"a tool that one lacks":        {trouble: engine.Trouble{Key: "lacks-tool quill", Machines: one}, wrong: "tool quill is missing on m2.", mends: "It is mended once m2 has it."},
		"a tool that several lack":     {trouble: engine.Trouble{Key: "lacks-tool quill", Machines: both}, wrong: "tool quill is missing on m1, m2.", mends: "It is mended once each of these machines has it."},
		"a tool that is nowhere":       {trouble: engine.Trouble{Key: "lacks-tool quill"}, wrong: "No machine has tool quill.", mends: "It is mended once a machine has it."},
		"a word of the prime":          {trouble: engine.Trouble{Key: "lacks-the word kiln on the prime"}, wrong: "The prime does not offer the word kiln.", mends: "It is mended once the prime offers it."},
		"no answer":                    {trouble: engine.Trouble{Key: "away-2", Title: "nut: no answer", Reason: "off", Machines: one}, wrong: "nut takes no work.", mends: "It is mended once it is on and its serve runs and reaches the server."},
		"no serve":                     {trouble: engine.Trouble{Key: "away-2", Title: "nut: not serving", Reason: "off", Machines: one}, wrong: "nut takes no work.", mends: "It is mended once its serve runs."},
		"it cannot work":               {trouble: engine.Trouble{Key: "away-2", Title: "nut: cannot work", Reason: "the commit is away", Machines: one}, wrong: "nut takes no work.", mends: "It is mended once the reason below is put right."},
		"an agent that fails":          {trouble: engine.Trouble{Key: "fails-scribe quill goose", Title: "scribe: unreachable", Reason: "signed out", Machines: one}, wrong: "scribe cannot be reached on m2.", mends: "It is mended once the reason below is put right and the agent answers there again."},
		"a failure with no reason":     {trouble: engine.Trouble{Key: "fails-scribe quill goose", Title: "scribe: unreachable", Machines: one}, wrong: "scribe cannot be reached on m2.", mends: "It is mended once its cause is put right and the agent answers there again."},
		"a limit":                      {trouble: engine.Trouble{Key: "limit-scribe quill goose", Title: "scribe: at its limit", Machines: both, Until: noon}, whose: engine.ForNobody, wrong: "scribe is at its limit on m1, m2.", mends: itself + "nothing is to be done."},
		"a limit that somebody joined": {trouble: engine.Trouble{Key: "limit-scribe quill goose", Title: "scribe: at its limit", Machines: one, Until: noon}, wrong: "scribe is at its limit on m2.", mends: itself + "the orchestrator sees whether more is needed."},
		"no room":                      {trouble: engine.Trouble{Key: "room", Title: "short of room"}, whose: engine.ForNobody, wrong: "Items that are ready wait, for no machine has a free place.", mends: "It ends by itself, and nothing is to be done."},
		"a standstill":                 {trouble: engine.Trouble{Key: "standstill", Title: "nothing starts: nut leads", Machines: one}, wrong: "Nothing is started, though work is ready and places are free.", mends: "It ends by itself, and the orchestrator sees whether more is needed."},
		"a machine held back by swap":  {trouble: engine.Trouble{Key: "memory-2", Title: "nut: held back by swap", Machines: one}, wrong: "nut is held back by swap.", mends: "It ends by itself, and the orchestrator sees whether more is needed."},
		"a machine that is awaited":    {trouble: engine.Trouble{Key: "pool", Title: "pool: nut has not joined", Reason: "nut took the place of desk"}, wrong: "The machine that takes the place of another in the pool has not joined.", mends: "It is mended once it has joined and passed its machine check."},
		"a machine short of memory":    {trouble: engine.Trouble{Key: "memory-2", Title: "nut: short of memory", Machines: one}, wrong: "nut is short of memory.", mends: "It ends by itself, and the orchestrator sees whether more is needed."},
		"a session without its role":   {trouble: engine.Trouble{Key: "brief-2 claude", Title: "claude on m2: a session did not get its role, for its brief did not end", Machines: one}, wrong: "A session of claude on m2 did not get its role.", mends: "It is mended once a session of claude there has got the brief."},
		"a step":                       {trouble: engine.Trouble{Key: "step-sto_a", Title: "Ode: cannot be done", Reason: "it only reads"}, wrong: "No machine can do the work that waits.", mends: "It is mended once the reason below is put right and a machine can do it."},
		"a full step":                  {trouble: engine.Trouble{Key: "full-open", Title: "open: full", Reason: "12 of 12"}, wrong: "Stories wait to get in at open, which is full.", mends: "It is mended once one there starts or ends."},
		"a queue":                      {trouble: engine.Trouble{Key: "queue-press", Title: "queue press: nothing moves"}, wrong: "Nothing moves in queue press.", mends: "It is mended once something leaves it."},
		"a parked step":                {trouble: engine.Trouble{Key: "parked-way-shut", Title: "shut of way: nothing moves"}, wrong: "Nothing moves at shut of way.", mends: "It is mended once something leaves it."},
		"an item that nothing moves":   {trouble: engine.Trouble{Key: "still-sto_a", Title: "sto_a: nothing moves it"}, wrong: "Nothing moves sto_a.", mends: "It is mended once something moves it: a time, another item, a person or an agent."},
		"one that others wait for":     {trouble: engine.Trouble{Key: "awaits-sto_x", Title: "sto_x: others wait for it, and it does not go on"}, wrong: "Items wait for sto_x, which does not go on.", mends: "It is mended once sto_x goes on, or nothing waits for it."},
		"a circle":                     {trouble: engine.Trouble{Key: "circle-sto_a", Title: "sto_a, sto_b: each waits for the other"}, wrong: "sto_a, sto_b wait for each other.", mends: "It is mended once one of them does not wait for another any more."},
		"one that comes no nearer":     {trouble: engine.Trouble{Key: "late-sto_a", Title: "sto_a: no nearer to its end"}, wrong: "sto_a came no nearer to its end for longer than this factory allows.", mends: "It is mended once it comes nearer to its end or is moved."},
		"a message":                    {trouble: engine.Trouble{Key: "message-7", Title: "Ode: not sent", Reason: "switched off"}, wrong: "A message to whoever asked was not sent.", mends: "It is mended once the reason below is put right."},
		"one of a later version":       {trouble: engine.Trouble{Key: "moon-1", Title: "moon: it is full"}, wrong: "moon: it is full.", mends: "The orchestrator decides what mends it."},
		"raised by hand":               {trouble: raised("The shop is closed. Nobody is there\nIt opens on Monday", "another shop, or a key. Ask ann"), wrong: "The shop is closed.", mends: "What would mend it: another shop, or a key."},
		"raised with no remedy":        {trouble: raised("Is the shop closed?", ""), wrong: "Is the shop closed?", mends: "The orchestrator decides what mends it."},
		"one that was resolved":        {trouble: engine.Trouble{Key: "lacks-tool quill", Machines: one, Told: engine.Told{Done: &engine.Handled{By: "ann"}}}, wrong: "tool quill is missing on m2.", mends: "It ends by itself, and nothing is to be done."},
	} {
		c.trouble.For = engine.ForOrchestrator
		if c.whose != "" {
			c.trouble.For = c.whose
		}
		if wrong, mends := query.Says(c.trouble, hosts); wrong != c.wrong || mends != c.mends {
			t.Errorf("%s says %q and %q, and not %q and %q", name, wrong, mends, c.wrong, c.mends)
		}
	}
}

func rowsOf(t *testing.T, f *query.Facts, parts string) (rows []map[string]any) {
	t.Helper()
	line, err := wholly(reads(t, parts).Tell(), f)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range line.Parts["actions"].Rows {
		var row map[string]any
		if err := json.Unmarshal(text, &row); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	return rows
}

func asksThem(id string) *engine.Item {
	it := story(id, "open", time.Hour)
	it.Call = &engine.OpenCall{Call: engine.Call{Kind: engine.CallDo, Title: "Bring ink"}, ID: 30, At: noon, For: engine.ForPerson}
	return it
}

func TestATroubleOfAnItemThatAlreadyWaitsAsAnActionIsNotListedAgain(t *testing.T) {
	t.Parallel()
	f := facts(asksThem("sto_a"), story("sto_b", "open", time.Hour))
	f.State.Troubles = []engine.Trouble{
		{ID: 21, Key: "step-sto_a", Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "cannot be done", Items: []string{"sto_a"}},
		{ID: 22, Key: "lacks-tool quill", Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "tool quill: missing", Items: []string{"sto_a"}},
		{ID: 23, Key: "late-sto_a", Kind: engine.KindLimit, For: engine.ForOrchestrator, Title: "sto_a: no nearer to its end", Items: []string{"sto_a"}},
	}
	f.Due = func() ([]engine.Action, error) {
		if f.State.Items["sto_a"].Call == nil {
			return nil, nil
		}
		return []engine.Action{{Item: "sto_a", Step: "open", Kind: engine.KindWait}}, nil
	}
	ids := func() (ids []any) {
		for _, row := range rowsOf(t, f, `"actions":{"give":["id"],"order":["id"]}`) {
			ids = append(ids, row["id"])
		}
		return ids
	}
	if got := fmt.Sprint(ids()); got != "[22 23 30]" {
		t.Errorf("while the item has an action these are listed: %s", got)
	}
	f.State.Items["sto_a"].Call = nil
	if got := fmt.Sprint(ids()); got != "[21 22 23]" {
		t.Errorf("after the answer these are listed: %s", got)
	}
}

func TestAnActionThatSomebodyRaisedIsListedWhileItsStoryWaitsForAnother(t *testing.T) {
	t.Parallel()
	f := facts(asksThem("sto_a"))
	f.Due = func() ([]engine.Action, error) {
		return []engine.Action{{Item: "sto_a", Step: "open", Kind: engine.KindWait}}, nil
	}
	f.State.Troubles = []engine.Trouble{{ID: 21, Key: "step-sto_a", Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "cannot be done", Items: []string{"sto_a"},
		Raised: []engine.Raising{{Kind: engine.KindBlocker, By: "scribe", As: engine.RaisedByAgent, Item: "sto_b", Step: "open", At: noon, Wrong: "No ink", Mends: "a bottle"}}}}
	rows := rowsOf(t, f, `"actions":{"give":["stops","raised"],"order":["id"]}`)
	if len(rows) != 2 || fmt.Sprint(rows[0]["stops"]) != "[sto_a sto_b]" {
		t.Fatalf("these are listed: %v", rows)
	}
	want := map[string]any{"by": "scribe", "as": "agent", "item": "sto_b", "step": "open", "kind": "blocker", "at": noon.Format(time.RFC3339), "wrong": "No ink", "mends": "a bottle"}
	if got := fmt.Sprint(rows[0]["raised"]); got != fmt.Sprint([]any{want}) {
		t.Errorf("who raised it is %s, and not %v", got, want)
	}
}

func TestATroubleThatWasPassedOnIsListedOnceWithItsQuestionItsAnswerAndWhatWasDone(t *testing.T) {
	t.Parallel()
	f := facts(asksThem("sto_a"))
	f.Due = func() ([]engine.Action, error) {
		return []engine.Action{{Item: "sto_a", Step: "open", Kind: engine.KindWait}}, nil
	}
	question := engine.Call{Kind: engine.CallDo, Title: "Buy a quill", Reason: "none is left", Steps: []string{"Go to the shop"}}
	for _, now := range []struct {
		told engine.Told
		want map[string]any
	}{
		{engine.Told{Call: &engine.OpenCall{Call: question, ID: 21, At: noon, For: engine.ForPerson}},
			map[string]any{"for": "person", "steps": []any{"Go to the shop"}, "question": map[string]any{"kind": "do", "title": "Buy a quill", "reason": "none is left"}}},
		{engine.Told{Answered: &engine.Replied{ID: 21, Call: question, Answer: engine.ReplyDone, Note: "it is in the drawer", By: "ann", At: noon}},
			map[string]any{"for": "orchestrator", "answered": map[string]any{"by": "ann", "at": noon.UTC().Format(time.RFC3339), "answer": "done", "note": "it is in the drawer"}}},
		{engine.Told{Done: &engine.Handled{By: "conductor", At: noon, Reason: "put it on the shelf"}},
			map[string]any{"for": "nobody", "resolved": map[string]any{"by": "conductor", "at": noon.UTC().Format(time.RFC3339), "reason": "put it on the shelf"}}},
	} {
		f.State.Troubles = []engine.Trouble{{ID: 21, Key: "step-sto_a", Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "cannot be done", Reason: "no quill", Items: []string{"sto_a"}, Told: now.told}}
		rows := rowsOf(t, f, `"actions":{"where":{"kind":"blocker"},"give":["id","for","title","reason","steps","question","answered","resolved"]}`)
		want := map[string]any{"id": 21.0, "title": "cannot be done", "reason": "no quill", "steps": []any{}, "question": nil, "answered": nil, "resolved": nil}
		maps.Copy(want, now.want)
		if len(rows) != 1 || fmt.Sprint(rows[0]) != fmt.Sprint(want) {
			t.Errorf("the list has %v, and not once %v", rows, want)
		}
	}
}

func TestABlockerIsGivenOnlyToWhoMaySeeTheFactory(t *testing.T) {
	t.Parallel()
	f := facts(asksThem("sto_mine"), story("sto_theirs", "open", time.Hour))
	f.State.Troubles = []engine.Trouble{{ID: 21, Key: "lacks-tool quill", Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "tool quill: missing", Follows: "No machine can do it",
		Since: noon.Add(-time.Hour), Machines: []string{"nut (host 2)"}, Items: []string{"sto_theirs"}, By: "satelle"}}
	const asks = `"actions":{"give":["kind","for","title","follows","by","machines","stops","item"],"order":["id"]}`
	all := rowsOf(t, f, asks)
	want := map[string]any{"id": 21.0, "kind": "blocker", "for": "orchestrator", "title": "tool quill: missing", "follows": "No machine can do it", "by": "satelle", "machines": []any{"nut"}, "stops": []any{"sto_theirs"}, "item": ""}
	if len(all) != 2 || fmt.Sprint(all[0]) != fmt.Sprint(want) {
		t.Errorf("who may see gets %v, and not first %v", all, want)
	}
	f.Reads = func(item string) error {
		if item != "sto_mine" {
			return fmt.Errorf("this needs the right see")
		}
		return nil
	}
	if own := rowsOf(t, f, asks); len(own) != 1 || own[0]["item"] != "sto_mine" {
		t.Errorf("who reads only their own story gets %v", own)
	}
}

func TestATroubleStaysWhileItsMachineHasNotSaidThatItIsOver(t *testing.T) {
	t.Parallel()
	const has, lacks, silent = `{"items":2,"has":["tool quill"]}`, `{"items":2,"lacks":{"tool quill":"it is not installed"}}`, `{"items":2}`
	lack := finder(hostWith(1, "desk", has), hostWith(2, "nut", lacks)).Troubles(nil, nil, nil)
	limit := finder(hostWith(1, "desk", has, scribe("", cloud.AtLimit)), hostWith(2, "nut", has, scribe("", cloud.AtLimit))).Troubles(nil, nil, nil)
	role := finder(hostWith(1, "desk", has), hostWith(2, "nut", `{"roleless":[{"program":"claude"}]}`)).Troubles(nil, nil, nil)
	if len(role) != 1 || len(lack) != 1 || len(limit) != 1 || len(limit[0].Machines) != 2 {
		t.Fatalf("they are %+v, %+v and %+v", lack, limit, role)
	}
	desk := hostWith(1, "desk", has, scribe("", cloud.Working))
	nut := func(change func(*cloud.Host)) cloud.Host {
		h := hostWith(2, "nut", silent, scribe("", cloud.Unchecked))
		change(&h)
		return h
	}
	other := scribe("", cloud.Working)
	other.Model = "swan"
	for name, c := range map[string]struct {
		hosts       []cloud.Host
		at          time.Duration
		lack, limit bool
		role        bool
	}{
		"it has said nothing":         {[]cloud.Host{desk, nut(func(*cloud.Host) {})}, 0, true, true, false},
		"it does not answer":          {[]cloud.Host{desk, nut(func(h *cloud.Host) { h.Gone = true })}, 0, true, true, true},
		"it only watches and is away": {[]cloud.Host{desk, nut(func(h *cloud.Host) { h.Gone, h.Does = true, staff.Watch })}, 0, false, false, true},
		"it does not serve":           {[]cloud.Host{desk, nut(func(h *cloud.Host) { h.Serves = false })}, 0, true, true, true},
		"its limit is over":           {[]cloud.Host{desk, nut(func(*cloud.Host) {})}, 2 * time.Hour, true, false, false},
		"it has it and works":         {[]cloud.Host{desk, nut(func(h *cloud.Host) { h.Offer, h.Agents = offertest.Of(has), desk.Agents })}, 0, false, false, false},
		"it is switched off":          {[]cloud.Host{desk, nut(func(h *cloud.Host) { h.Offer = offertest.Of(`{"stops":true}`) })}, 0, false, false, true},
		"it is taken out":             {[]cloud.Host{desk}, 0, false, false, false},
		"the factory has another":     {[]cloud.Host{hostWith(1, "desk", silent, other), nut(func(h *cloud.Host) { h.Gone = true })}, 0, false, false, true},
	} {
		f := finder(c.hosts...)
		f.At = noon.Add(c.at)
		if got := f.Stays(lack[0]); got != c.lack {
			t.Errorf("%s: the tool that is missing stays: %t", name, got)
		}
		if got := f.Stays(limit[0]); got != c.limit {
			t.Errorf("%s: the agent at its limit stays: %t", name, got)
		}
		if got := f.Stays(role[0]); got != c.role {
			t.Errorf("%s: the session without its role stays: %t", name, got)
		}
	}
}

func lackingOf(f query.Finder, need string, open []engine.Trouble, nowhere map[string]query.Nowhere) (found engine.Trouble) {
	for _, t := range f.Troubles(open, nowhere, nil) {
		if t.Key == query.LackKey(need) {
			found = t
		}
	}
	return found
}

func withWay(change func(set *engine.Set, way *engine.Workflow), hosts ...cloud.Host) query.Finder {
	f := finder(hosts...)
	set := f.Applied.Sets["v"]
	set.Gates = map[string]engine.Gate{"sealed": {Command: "seal", Secrets: []string{"ONE"}}}
	way := set.Workflows["way"]
	way.Steps["open"] = engine.Step{Command: "open"}
	if change != nil {
		change(set, &way)
	}
	set.Workflows["way"] = way
	return f
}

func namesONE(_ *engine.Set, way *engine.Workflow) {
	way.Steps["open"] = engine.Step{Command: "open", Secrets: []string{"ONE"}}
}

func TestAMissingSecretIsAnActionOnlyForMachinesWhoseWorkNamesIt(t *testing.T) {
	t.Parallel()
	const old, reads, silent = `{"lacks":{"secret ONE":"it is old"}}`, `{"has":["secret ONE"]}`, `{}`
	as := func(role string) string { return `{"can_run":["` + role + `"],"lacks":{"secret ONE":"it is old"}}` }
	desk, nut := func(offer string) cloud.Host { return hostWith(1, "desk", offer) }, func(offer string) cloud.Host { return hostWith(2, "nut", offer) }
	gives := func(does string, h cloud.Host) cloud.Host {
		h.Does = does
		return h
	}
	roles := func(change func(*engine.Set, *engine.Workflow)) func(*engine.Set, *engine.Workflow) {
		return func(set *engine.Set, way *engine.Workflow) {
			set.CanRun = &engine.CanRun{Roles: []string{"smith", "clerk"}, Workflows: map[string][]string{"smith": {"way"}, "clerk": {"other"}}, Gates: map[string][]string{}}
			change(set, way)
		}
	}
	step := func(s engine.Step) func(*engine.Set, *engine.Workflow) {
		return func(_ *engine.Set, way *engine.Workflow) { way.Steps["open"] = s }
	}
	gate := func(s engine.Step) func(*engine.Set, *engine.Workflow) {
		s.Command = "open"
		return roles(step(s))
	}
	const onDesk, onNut, onBoth = "[desk (host 1)]", "[nut (host 2)]", "[desk (host 1) nut (host 2)]"
	inNeeds := engine.Step{Command: "open", Needs: []string{"sealed"}}
	waits := map[string]query.Nowhere{"sto_a": {Why: "nobody reads it", Needs: []string{"secret ONE"}}}
	was := []engine.Trouble{{Key: query.LackKey("secret ONE"), Reason: "m1: it was old"}}
	for name, c := range map[string]struct {
		change  func(*engine.Set, *engine.Workflow)
		hosts   []cloud.Host
		pool    bool
		open    []engine.Trouble
		nowhere map[string]query.Nowhere
		want    string
	}{
		"nothing names it":                          {hosts: []cloud.Host{desk(old), nut(old)}},
		"a step names it and no machine has a role": {change: namesONE, hosts: []cloud.Host{desk(old), nut(old)}, want: onBoth},
		"a step of another role":                    {change: roles(namesONE), hosts: []cloud.Host{desk(as("clerk"))}},
		"a step of its role":                        {change: roles(namesONE), hosts: []cloud.Host{desk(as("smith"))}, want: onDesk},
		"a role that is not listed":                 {change: roles(namesONE), hosts: []cloud.Host{desk(as("baker"))}},
		"only one of two has the work":              {change: roles(namesONE), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onNut},
		"another machine reads it":                  {change: namesONE, hosts: []cloud.Host{desk(reads), nut(old)}, want: onNut},
		"a gate in needs":                           {change: gate(inNeeds), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onNut},
		"a gate in gates":                           {change: gate(engine.Step{Gates: [][]string{{"sealed"}}}), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onNut},
		"a gate before a push":                      {change: gate(engine.Step{BeforePush: []string{"sealed"}}), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onNut},
		"a gate of a route": {change: roles(func(_ *engine.Set, way *engine.Workflow) {
			way.Routes = []engine.Route{{Gates: [][]string{{"sealed"}}}}
		}), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onNut},
		"a gate that another role lists": {change: roles(func(set *engine.Set, way *engine.Workflow) {
			way.Steps["open"], set.CanRun.Gates["clerk"] = inNeeds, []string{"sealed"}
		}), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onDesk},
		"a step of the prime": {change: roles(step(engine.Step{Command: "open", Prime: true, Secrets: []string{"ONE"}})), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith")), hostWith(3, "attic", old)}, want: onDesk},
		"the workflow that applies": {change: roles(func(set *engine.Set, way *engine.Workflow) {
			namesONE(set, way)
			set.Applies = &engine.Applies{Workflow: "way"}
		}), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onDesk},
		"the gate of a look":                             {change: roles(func(_ *engine.Set, way *engine.Workflow) { way.Look = &engine.Look{Gate: "sealed"} }), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onDesk},
		"the secret of the pool that nobody reads":       {pool: true, hosts: []cloud.Host{desk(old), nut(old)}, want: "[]"},
		"the secret of the pool that one reads":          {pool: true, hosts: []cloud.Host{desk(old), nut(reads)}, open: was},
		"the secret of the pool that one may read":       {pool: true, hosts: []cloud.Host{desk(old), nut(silent)}},
		"the open one of the pool while one may read it": {pool: true, hosts: []cloud.Host{desk(old), nut(silent)}, open: was, want: "[]"},
		"the pool beside one that is given no secret":    {pool: true, hosts: []cloud.Host{desk(old), gives(staff.Own, nut(silent))}, want: "[]"},
		"the pool and a step that name it":               {pool: true, change: roles(namesONE), hosts: []cloud.Host{desk(as("clerk")), nut(as("smith"))}, want: onNut},
		"a story waits for it":                           {hosts: []cloud.Host{desk(old)}, nowhere: waits, want: "[] [sto_a]"},
	} {
		f := withWay(c.change, c.hosts...)
		if c.pool {
			f.Pool = "ONE"
		}
		found, got := lackingOf(f, "secret ONE", c.open, c.nowhere), ""
		if found.Key != "" {
			got = fmt.Sprint(found.Machines)
			if len(found.Items) != 0 {
				got += " " + fmt.Sprint(found.Items)
			}
			if found.Reason == "" {
				t.Errorf("%s: it gives no reason: %+v", name, found)
			}
		}
		if got != c.want {
			t.Errorf("%s: it names %q, and not %q", name, got, c.want)
		}
		if c.pool && found.Key != "" && c.want == "[]" && found.Follows != "No machine has it, and no work waits for it now" {
			t.Errorf("%s: it says %q", name, found.Follows)
		}
	}
	f := withWay(namesONE, desk(reads), nut(old), gives(staff.Own, hostWith(3, "attic", silent)))
	if got := lackingOf(f, "secret ONE", nil, nil).Follows; got != "The work that needs it goes on at m1" {
		t.Errorf("where one machine reads it the action says %q", got)
	}
}

const (
	noLandlock = "landlock_create_ruleset: function not implemented"
	noDumpable = "prctl(PR_SET_DUMPABLE): operation not permitted"
	noMode     = "chmod /opt/satelle: operation not permitted"
)

func openBy(why, more string) string {
	return fmt.Sprintf(`{"lacks":{%q:%q%s}`, cloud.KeptApart, why, more)
}

func TestAMachineThatCannotKeepAgentsApartIsAnActionThatSaysWhatCanBeRead(t *testing.T) {
	t.Parallel()
	const (
		reads, cannot, untried = `},"has":["secret ONE"]`, `,"secret ONE":"it is old"}`, `}`
		beside                 = " an agent can read the environment of a script, a step or a gate with a secret that runs beside it"
		script, agent          = " a script can read satelle serve", " an agent can read satelle serve"
	)
	desk := func(why, more string) cloud.Host { return hostWith(1, "desk", openBy(why, more)) }
	idle := desk(noLandlock, reads)
	idle.Does = staff.Own
	for name, c := range map[string]struct {
		change func(*engine.Set, *engine.Workflow)
		hosts  []cloud.Host
		want   string
	}{
		"only Landlock and no secret in its work":             {hosts: []cloud.Host{desk(noLandlock, reads)}},
		"only Landlock and a secret that it reads":            {change: namesONE, hosts: []cloud.Host{desk(noLandlock, reads)}, want: "No work stops; on m1" + beside},
		"only Landlock and a secret that it cannot read":      {change: namesONE, hosts: []cloud.Host{desk(noLandlock, cannot)}},
		"only Landlock on a machine that is given no secret":  {change: namesONE, hosts: []cloud.Host{idle}},
		"a secret that the only machine did not try":          {change: namesONE, hosts: []cloud.Host{desk(noLandlock, untried)}, want: "No work stops; on m1" + beside},
		"a secret that one of two has not said it can read":   {change: namesONE, hosts: []cloud.Host{desk(noLandlock, untried), hostWith(2, "nut", "{}")}},
		"no new rights can be ruled out":                      {hosts: []cloud.Host{desk("prctl(PR_SET_NO_NEW_PRIVS): operation not permitted", untried)}},
		"only the call that hides serve":                      {hosts: []cloud.Host{desk(noDumpable, untried)}, want: "No work stops; on m1" + script},
		"only the mode of the program":                        {hosts: []cloud.Host{desk(noMode, untried)}, want: "No work stops; on m1" + script},
		"a refusal that nobody knows":                         {hosts: []cloud.Host{desk("moon: it is full", untried)}, want: "No work stops; on m1" + script},
		"Landlock and the call":                               {hosts: []cloud.Host{desk(noDumpable+"\n"+noLandlock, untried)}, want: "No work stops; on m1" + agent},
		"Landlock and the mode, and a secret that it reads":   {change: namesONE, hosts: []cloud.Host{desk(noMode+"\n"+noLandlock, reads)}, want: "No work stops; on m1" + beside + "; on m1" + agent},
		"three machines, each with something else that opens": {change: namesONE, hosts: []cloud.Host{desk(noLandlock, reads), hostWith(2, "nut", openBy(noMode, reads)), hostWith(3, "attic", openBy(noDumpable+"\n"+noLandlock, cannot))}, want: "No work stops; on m1" + beside + "; on m2" + script + "; on m3" + agent},
	} {
		if got := lackingOf(withWay(c.change, c.hosts...), cloud.KeptApart, nil, nil).Follows; got != c.want {
			t.Errorf("%s: it says %q, and not %q", name, got, c.want)
		}
	}
}

func TestAnOpenActionWithoutAGroundEndsAlsoWhileItsMachineIsAway(t *testing.T) {
	t.Parallel()
	const reads, cannot = `},"has":["secret ONE"]`, `,"secret ONE":"it is old"}`
	both := openBy(noLandlock, cannot)
	was := func(need string) engine.Trouble {
		return engine.Trouble{Key: query.LackKey(need), Kind: engine.KindLimit, For: engine.ForOrchestrator, Title: need + ": missing",
			Follows: "No machine has it, and no work waits for it now", Reason: "m1: it is old; m2: it is old", Machines: []string{"desk (host 1)", "nut (host 2)"}}
	}
	for name, c := range map[string]struct {
		change func(*engine.Set, *engine.Workflow)
		pool   string
		need   string
		desk   string
		nut    string
		away   bool
		stays  bool
	}{
		"a secret that nothing names":              {need: "secret ONE", desk: both, nut: both},
		"a secret of the pool that one reads":      {pool: "ONE", need: "secret ONE", desk: openBy(noLandlock, reads), nut: both},
		"Landlock where nothing names a secret":    {need: cloud.KeptApart, desk: both, nut: both},
		"Landlock where the secret cannot be read": {change: namesONE, need: cloud.KeptApart, desk: both, nut: both},
		"a secret that a step names":               {change: namesONE, need: "secret ONE", desk: `{"has":["secret ONE"]}`, nut: both, away: true, stays: true},
		"Landlock where the secret is read":        {change: namesONE, need: cloud.KeptApart, desk: `{"has":["agents kept from secrets"]}`, nut: openBy(noLandlock, reads), away: true, stays: true},
		"Landlock before the secret was tried":     {change: namesONE, need: cloud.KeptApart, desk: `{"has":["agents kept from secrets"]}`, nut: openBy(noLandlock, "}"), stays: true},
	} {
		for _, away := range []bool{false, true} {
			if c.away && !away {
				continue
			}
			nut := hostWith(2, "nut", c.nut)
			nut.Gone, nut.Serves = away, !away
			f := withWay(c.change, hostWith(1, "desk", c.desk), nut)
			f.Pool = c.pool
			open := was(c.need)
			if found := lackingOf(f, c.need, []engine.Trouble{open}, nil); found.Key != "" {
				t.Errorf("%s, away %v: it is found again as %+v", name, away, found)
			}
			if stays := f.Stays(open); stays != c.stays {
				t.Errorf("%s, away %v: that it stays is %v", name, away, stays)
			}
		}
	}
}
