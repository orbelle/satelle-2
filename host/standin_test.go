package host

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func TestWorkOfAnAgentThatIsNotSignedInGoesOnlyWhereItsFallbackMayDoIt(t *testing.T) {
	t.Parallel()
	agent := func(name, family, more string) string {
		return fmt.Sprintf("[agents.%s]\nprogram = \"claude\"\nmodel = \"%s\"\nfamily = \"%s\"\nlimit = \"1m\"\n%s", name, name, family, more)
	}
	agents := agent("coder", "one", "fallback = \"spare\"\n") + agent("spare", "two", "") + agent("tired", "one", "fallback = \"spent\"\n") + agent("spent", "two", "")
	w := newSmall(t)
	w.allows("first", "")
	w.put(map[string]string{agentsFile: agents})
	w.story("sto_1", "child")
	commit := w.beside(func() {
		w.edit(agentsFile, "fallback = \"spare\"", "fallback = \"other\"\n"+agent("other", "three", ""))
	})
	tried := w.tried(commit)
	w.pushed.Store(commitOf(commit)+" for "+tried, commit)
	limit := engine.Limit{Account: engine.Account{Agent: "spent", Program: "claude", Model: "spent"}, Until: time.Now().Add(time.Hour)}
	w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })

	const out, absent = "cannot: Not logged in", "cannot: claude is not installed on this machine"
	coder, spare, tired, spent := agentOf("coder"), agentOf("spare"), agentOf("tired"), agentOf("spent")
	there := func(lacks map[string]string, has ...string) offer {
		return offer{Items: 2, Has: append(has, repositoryOf("child"), remoteOf("child"), commitOf(commit)), Lacks: lacks}
	}
	works := engine.Action{Item: "sto_1", Step: "first", Kind: engine.KindAgent, Agent: "coder"}
	judges := func(families ...string) engine.Action {
		a := works
		a.Gate, a.OtherFamily, a.Families = "review", true, families
		return a
	}
	exhausted, trying := works, works
	exhausted.Agent, trying.Item = "tired", tried
	for name, c := range map[string]struct {
		work   engine.Action
		second offer
		third  offer
		at     string
		agent  string
		why    string
		never  bool
	}{
		"the fallback works":                {works, there(map[string]string{coder: out}, spare), offer{}, "host 2", "spare", "", false},
		"the agent is not installed there":  {works, there(map[string]string{coder: absent}, spare), offer{}, "host 2", "spare", "", false},
		"the fallback is not signed in":     {works, there(map[string]string{coder: out, spare: out}), offer{}, "", "", "agent spare: " + out, true},
		"the fallback is not looked at yet": {works, there(map[string]string{coder: out}), offer{}, "", "", "it has not said that it has agent spare", false},
		"the fallback is at its limit":      {exhausted, there(map[string]string{tired: out}, spent), offer{}, "", "", "its fallback spent is at its limit until ", false},
		"the fallback did the work":         {judges("two"), there(map[string]string{coder: out}, spare), offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"another family did the work":       {judges("three"), there(map[string]string{coder: out}, spare), offer{}, "host 2", "spare", "", false},
		"not installed, the same family":    {judges("two"), there(map[string]string{coder: absent}, spare), offer{}, "", "", "its fallback spare is of the family two, which did the work", true},
		"not installed, another family":     {judges("three"), there(map[string]string{coder: absent}, spare), offer{}, "host 2", "spare", "", false},
		"the agent fails otherwise":         {works, there(map[string]string{coder: "cannot: it crashed"}, spare), offer{}, "", "", "it has not got agent coder: cannot: it crashed", true},
		"the agent is signed in there":      {works, there(nil, coder, spare), offer{}, "host 2", "coder", "", false},
		"a third machine uses the fallback": {works, there(nil, coder, spare), there(map[string]string{coder: out}, spare), "host 2", "coder", "", false},
		"a trial has a fallback of its own": {trying, there(map[string]string{agentAt("coder", commit): out}, agentAt("other", commit)), offer{}, "host 2", "other", "", false},
	} {
		hosts := []cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}}
		for i, o := range []offer{c.second, c.third} {
			if o.Items == 0 {
				continue
			}
			text, err := offerText(o)
			must(t, err)
			hosts = append(hosts, cloud.Host{ID: int64(i + 2), Machine: fmt.Sprint("box-", i+2), Serves: true, Offer: text})
		}
		w.role.know(hosts)
		for _, need := range []string{repositoryOf("child"), coder, tired, agentAt("coder", commit)} {
			w.able.found[need] = finding{until: time.Now().Add(time.Hour), fault: "cannot: it crashed here"}
		}
		w.checkPasses()
		who, why, _ := w.assign(t.Context(), c.work)
		if who != c.at || !strings.Contains(why, c.why) || strings.HasPrefix(why, nobody) != c.never {
			t.Errorf("%s: it goes to %q: %s", name, who, why)
			continue
		}
		if who == "" {
			if why == "" {
				t.Errorf("%s: it does not say why it waits", name)
			}
			continue
		}
		before, err := w.author(t.Context(), c.work)
		must(t, err)
		author, err := w.authorAt(t.Context(), c.work, who, before)
		must(t, err)
		if stands := c.agent != c.work.Agent; author.Agent != c.agent || (author.For == c.work.Agent) != stands || author.Session != before.Session ||
			strings.Contains(author.Reason, "agent coder is not signed in on m2: "+out) != (stands && c.second.Lacks[coder] != absent) ||
			strings.Contains(author.Reason, "agent coder is not installed on m2: "+absent) != (stands && c.second.Lacks[coder] == absent) {
			t.Errorf("%s: it is done by %+v", name, author)
		}
		if c.third.Items == 0 {
			continue
		}
		if author, err = w.authorAt(t.Context(), c.work, "host 3", before); err != nil || author.Agent != "spare" || author.Family != "two" || author.For != "coder" {
			t.Errorf("%s: on the third machine it is done by %+v, %v", name, author, err)
		}
	}
}
