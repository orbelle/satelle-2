package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func ownersCheckout() frame.Frame {
	f := fixture()
	f.Policy = "b3f45682aec0ffee"
	f.Member = "satelle-2"
	f.Primary = &frame.Primary{Holder: "driver", Host: "nuc", Epoch: 3, Version: "2.2.123", Commit: "abcdef1234", Until: "2026-12-19T13:00:00Z", Live: true}
	f.Hosts = []factory.HostLoad{{Host: "nuc", Running: 1, MaxParallel: 4, Primary: true, Ready: true}, {Host: "spare", MaxParallel: 2, Ready: true}}
	f.Flow = &frame.Flow{Open: 5, Limit: 20, OpenWork: factory.OpenWork{Active: 3, Backlog: 2},
		Deferred:  []factory.DeferredStory{{Source: "story.md", Title: "Later", Actor: "claude", At: "2026-12-18T10:00:00Z", SHA256: strings.Repeat("c", 64)}},
		Substrate: map[string]int{"self": 177, "satelle-2": 265}}
	f.Driver = &frame.Driver{Version: "2.2.107", Commit: "d542f57aa", Build: "release", Running: false, Latest: "2.2.123", Releases: 16,
		State: frame.DriverUnknown, Why: "member satelle-2 has no checkout on this host"}
	f.Reload = "binary, policy (declared)"
	f.Backups = []frame.Backup{{Agent: "claude-api", Item: "sto_1a2b3c4d", Station: "code", InsteadOf: "claude", Spend: "paid"}}
	f.Agents = []frame.Agent{{Agent: "claude", State: frame.AgentAvailable}, {Agent: "gemini", State: frame.AgentAvailable}}
	f.Warnings = frame.Warnings(f, frame.HostFacts{Host: "owner-laptop"})
	return f
}

func headerOf(lines []string) []string {
	var out []string
	for _, line := range lines {
		if line == "" {
			break
		}
		if strings.HasPrefix(line, "  ") && len(out) > 0 {
			out[len(out)-1] += " " + strings.TrimSpace(line)
			continue
		}
		out = append(out, line)
	}
	return out
}

func TestAC1ACheckoutThatRunsNoServeShowsNoLocalDriverBuildOrReload(t *testing.T) {
	f := ownersCheckout()
	for _, width := range []int{80, 120, 200} {
		text := strings.Join(Render(f, View{}, width, 0), "\n")
		for _, banned := range []string{"driver 2.2.107", "2.2.107", "d542f57", "not running", "release build", "releases behind", "main ?", "reload", "substrate"} {
			if strings.Contains(text, banned) {
				t.Fatalf("AC1: width %d: the TUI shows %q of the local driver:\n%s", width, banned, text)
			}
		}
	}
}

func TestAC2AHealthyFactorysHeaderIsItsFieldsAndNothingElse(t *testing.T) {
	f := ownersCheckout()
	fields := f.Header()
	if names := fieldNames(fields); !slices.Equal(names, []string{"factory", "policy", "hub", "primary", "hosts", "open work"}) {
		t.Fatalf("AC2: header fields %q", names)
	}
	want := []string{
		"press  policy b3f45682aec0 observe  hub ok",
		"primary: nuc epoch 3 (driver, build 2.2.123 abcdef1, until 2026-12-19T13:00:00Z)",
		"hosts: nuc 1/4 sessions (primary), spare 0/2 sessions",
		"open work: 5 of 20 not started ([flow] open_limit), below the limit",
	}
	for _, width := range []int{80, 120, 200} {
		got := headerOf(Render(f, View{}, width, 0))
		if strings.Join(squeezeAll(got), "\n") != strings.Join(squeezeAll(want), "\n") {
			t.Fatalf("AC2: width %d: header\n%s\nwant\n%s", width, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	for _, fd := range fields {
		if !strings.Contains(strings.Join(squeezeAll(want), "\n"), fd.Value) {
			t.Fatalf("AC2: field %s value %q is not in the header", fd.Name, fd.Value)
		}
	}
}

func fieldNames(fs []frame.Field) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Name
	}
	return out
}

func TestAC3ABlockingHostConditionIsOneRedOrAmberLineWithItsAct(t *testing.T) {
	for _, tc := range []struct {
		name  string
		facts frame.HostFacts
		style string
		line  string
	}{
		{"serve stopped on a joined host", frame.HostFacts{Host: "spare", Joined: true}, red,
			"this host (spare) is joined but its satelle serve is stopped; start it: satelle serve"},
		{"policy revision missing", frame.HostFacts{Host: "owner-laptop", PolicyMissing: true}, red,
			"this host lacks the applied policy b3f45682aec0; fetch it: git pull in the control checkout"},
		{"build behind the primary's", frame.HostFacts{Host: "owner-laptop", Build: "2.2.107", Behind: 16}, yellow,
			"this host runs 2.2.107, 16 releases behind the primary's 2.2.123; satelle update, then restart satelle serve"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := ownersCheckout()
			f.Warnings = frame.Warnings(f, tc.facts)
			lines, _ := draw(f, View{}, 160, 0, true)
			var hits []string
			for _, line := range lines {
				if strings.Contains(escape.ReplaceAllString(line, ""), "this host") {
					hits = append(hits, line)
				}
			}
			if len(hits) != 1 || hits[0] != "\x1b["+tc.style+"m"+tc.line+"\x1b[0m" {
				t.Fatalf("AC3: lines naming this host %q, want one %s line %q", hits, tc.style, tc.line)
			}
			plain := Render(f, View{}, 160, 0)
			if i := slices.Index(plain, tc.line); i < 0 || i > slices.Index(plain, "[Activity] Requests Flow") {
				t.Fatalf("AC3: the warning is not in the header:\n%s", strings.Join(plain, "\n"))
			}
		})
	}
}

func TestAC4StatusPrintsEveryFieldTheHeaderLeavesOut(t *testing.T) {
	f := ownersCheckout()
	status := strings.Join(Status(f, 80), "\n")
	tui := strings.Join(Render(f, View{}, 80, 0), "\n")
	for _, want := range []string{
		"press  member satelle-2  policy b3f45682aec0 observe  hub ok",
		"driver 2.2.107 d542f57 release build (not running)",
		"16 releases behind release 2.2.123",
		"main ? (member satelle-2 has no checkout on this host)",
		"backups in use: claude-api (paid) for claude on sto_1a2b3c4d at code",
		"agents:\n  claude available\n  gemini available",
		"reload: binary, policy (declared)",
		"deferred story.md \"Later\" by claude",
		"3 active, 2 in backlog",
		"substrate every session receives (bytes): satelle-2 265, self 177",
	} {
		if !strings.Contains(status, want) {
			t.Errorf("AC4: status lacks %q:\n%s", want, status)
		}
		if strings.Contains(tui, want) {
			t.Errorf("AC4: the TUI header shows %q, which only status should", want)
		}
	}
	for _, fd := range f.Header()[3:] {
		if !strings.Contains(squeeze(status), fd.Name+": "+fd.Value) {
			t.Errorf("AC4: status lacks the header field %s: %s", fd.Name, fd.Value)
		}
	}
}
