package assets

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func css(t *testing.T, name string) string {
	t.Helper()
	return string(read(name))
}

func block(t *testing.T, sheet, selector string) string {
	t.Helper()
	at := strings.Index(sheet, selector+" {")
	if at < 0 {
		t.Fatalf("no rule %q", selector)
	}
	end := strings.Index(sheet[at:], "}")
	return sheet[at : at+end]
}

var colourToken = regexp.MustCompile(`(--[a-z-]+):\s*(#[0-9a-fA-F]{6});`)

func palette(rules ...string) map[string]string {
	out := map[string]string{}
	for _, r := range rules {
		for _, m := range colourToken.FindAllStringSubmatch(r, -1) {
			out[m[1]] = m[2]
		}
	}
	return out
}

func channels(hex string) (r, g, b float64) {
	v, _ := strconv.ParseUint(hex[1:], 16, 32)
	return float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255
}

func luminance(hex string) float64 {
	lin := func(c float64) float64 {
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	r, g, b := channels(hex)
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func hueSaturation(hex string) (float64, float64) {
	r, g, b := channels(hex)
	hi, lo := max(r, g, b), min(r, g, b)
	if hi == lo {
		return 0, 0
	}
	d := hi - lo
	var h float64
	switch hi {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return math.Mod(h*60+360, 360), d / hi
}

func TestAC7StateColoursMatchTheTUIAndMeetWCAGAA(t *testing.T) {
	tokens := css(t, "css/tokens.css")
	light := palette(block(t, tokens, ":root"))
	dark := palette(block(t, tokens, ":root"), block(t, tokens, `[data-theme="dark"]`))
	for theme, p := range map[string]map[string]string{"light": light, "dark": dark} {
		for _, fg := range []string{"--ink", "--muted", "--accent", "--state-running", "--state-waiting", "--state-held", "--state-parked", "--state-done"} {
			for _, bg := range []string{"--bg", "--panel", "--row-hover", "--chip"} {
				if p[fg] == "" || p[bg] == "" {
					t.Fatalf("AC7: %s theme lacks %s or %s", theme, fg, bg)
				}
				if c := contrast(p[fg], p[bg]); c < 4.5 {
					t.Errorf("AC7: %s %s on %s is %.2f:1, below WCAG AA 4.5:1", theme, fg, bg, c)
				}
			}
		}
		for token, want := range map[string][2]float64{"--state-running": {90, 160}, "--state-waiting": {35, 60}, "--state-held": {-15, 15}} {
			h, _ := hueSaturation(p[token])
			if h > 180 {
				h -= 360
			}
			if h < want[0] || h > want[1] {
				t.Errorf("AC7: %s %s hue %.0f is not the TUI's colour", theme, token, h)
			}
		}
		if _, s := hueSaturation(p["--state-parked"]); s > 0.2 {
			t.Errorf("AC7: %s --state-parked is not dim (saturation %.2f)", theme, s)
		}
	}
	dash := css(t, "css/dash.css")
	for tone, token := range map[string]string{"running": "--state-running", "waiting": "--state-waiting", "held": "--state-held", "parked": "--state-parked"} {
		if !strings.Contains(dash, ".tone-"+tone+" { color: var("+token+"); }") {
			t.Errorf("AC7: .tone-%s is not coloured %s", tone, token)
		}
	}
}

func TestAC7HeadingsAndSpacingFollowOneScale(t *testing.T) {
	dash := css(t, "css/dash.css")
	size := regexp.MustCompile(`font-size:\s*([0-9.]+)em`)
	m := size.FindStringSubmatch(block(t, dash, ".dash h2"))
	if m == nil {
		t.Fatal("AC7: the panel title has no em size")
	}
	if v, _ := strconv.ParseFloat(m[1], 64); v > 1.25 {
		t.Errorf("AC7: a panel title is %sem, larger than 1.25 times body text", m[1])
	}
	if m := size.FindStringSubmatch(block(t, dash, ".dash h1")); m == nil {
		t.Error("AC7: the page title has no em size")
	} else if v, _ := strconv.ParseFloat(m[1], 64); v > 1.5 {
		t.Errorf("AC7: the page title is %sem, not scaled down", m[1])
	}
	spacing := regexp.MustCompile(`(?m)^\s*(margin|padding|gap)[a-z-]*:\s*([^;]+);`)
	allowed := regexp.MustCompile(`^(0|var\(--space-[1-6]\)|var\(--gutter\))$`)
	for _, m := range spacing.FindAllStringSubmatch(dash, -1) {
		for _, v := range strings.Fields(m[2]) {
			if !allowed.MatchString(v) {
				t.Errorf("AC7: %s: %s uses %q, off the spacing scale", m[1], m[2], v)
			}
		}
	}
	tokens := css(t, "css/tokens.css")
	for _, want := range []string{"--space-1: 0.25rem;", "--space-2: 0.5rem;", "--space-3: 0.75rem;", "--space-4: 1rem;", "--space-5: 1.5rem;", "--space-6: 2rem;"} {
		if !strings.Contains(tokens, want) {
			t.Errorf("AC7: tokens.css lacks %s", want)
		}
	}
}

func TestAC5TheDashboardIsWideCentredAndResponsive(t *testing.T) {
	server, dash := css(t, "css/server.css"), css(t, "css/dash.css")
	if !strings.Contains(block(t, server, ".server"), "--page-max: 1400px;") {
		t.Error("AC5: the dashboard width is not 1400px")
	}
	if !regexp.MustCompile(`(?s)\.server main\.page,\s*\.server \.site-footer \{[^}]*max-width: var\(--content-max\);`).MatchString(server) {
		t.Error("AC5: the shared main is not capped at --page-max")
	}
	if strings.Contains(dash, "main.dash") {
		t.Error("AC5: the dashboard sets its own width beside the shared layout")
	}
	if !strings.Contains(css(t, "css/page.css"), "margin: 0 auto;") {
		t.Error("AC5: main is not centred")
	}
	for _, want := range []string{
		".panels {\n  display: grid;\n  grid-template-columns: repeat(2, minmax(0, 1fr));",
		"@media (min-width: 1200px) {\n  .panels { grid-template-columns: repeat(3, minmax(0, 1fr)); }\n}",
		"@media (max-width: 699px) {\n  .panels { grid-template-columns: minmax(0, 1fr); }\n}",
		".grid-table td.id, .grid-table td.num, .grid-table td.name, .grid-table td.counts, .grid-table td.load { white-space: nowrap; }",
		".grid-table td.counts .badges { flex-wrap: nowrap; }",
	} {
		if !strings.Contains(dash, want) {
			t.Errorf("AC5: dash.css lacks %q", want)
		}
	}
	if !strings.Contains(block(t, dash, ".grid-table th"), "white-space: nowrap;") || !strings.Contains(block(t, dash, ".badge"), "white-space: nowrap;") {
		t.Error("AC5/AC6: headings or badges wrap")
	}
}

func TestAC7NothingLoadsFromAnotherOrigin(t *testing.T) {
	for _, name := range []string{"css/tokens.css", "css/page.css", "css/header.css", "css/footer.css", "css/dash.css"} {
		sheet := css(t, name)
		if strings.Contains(sheet, "@import") || regexp.MustCompile(`url\(\s*["']?(https?:)?//`).MatchString(sheet) {
			t.Errorf("AC7: %s loads from another origin", name)
		}
	}
	partials, err := partialsFS.ReadFile("partials/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`<(?:script|link)[^>]*(?:src|href)="([^"]*)"`).FindAllStringSubmatch(string(partials), -1) {
		if !strings.HasPrefix(m[1], `{{asset `) {
			t.Errorf("AC7: the layout loads %q, not a same-origin asset", m[1])
		}
	}
	if !strings.Contains(CSP, "script-src 'self'") || !strings.Contains(CSP, "font-src 'self'") || !strings.Contains(CSP, "style-src 'self'") {
		t.Errorf("AC7: CSP %q", CSP)
	}
}

func TestAC1AC5TheStoppedNoticeIsQuietAndMeetsWCAGAAInBothThemes(t *testing.T) {
	dash := css(t, "css/dash.css")
	rule := block(t, dash, ".factory-stopped")
	if !strings.Contains(rule, "color: var(--ink);") {
		t.Errorf("AC1: the notice is not in the page's text colour: %s", rule)
	}
	for _, loud := range []string{"background", "animation"} {
		if strings.Contains(rule, loud) {
			t.Errorf("AC1: the notice has %s: %s", loud, rule)
		}
	}
	if strings.Contains(dash, "@keyframes factory-stopped") {
		t.Error("AC1: the notice still flashes")
	}
	if dot := block(t, dash, ".factory-stopped .status-dot"); !strings.Contains(dot, "background: var(--warn);") {
		t.Errorf("AC1: the status dot is not the warning colour: %s", dot)
	}
	tokens := css(t, "css/tokens.css")
	light := palette(block(t, tokens, ":root"))
	dark := palette(block(t, tokens, ":root"), block(t, tokens, `[data-theme="dark"]`))
	for theme, rule := range map[string]string{"light": block(t, tokens, ":root"), "dark": block(t, tokens, `[data-theme="dark"]`)} {
		if strings.Contains(rule, "--warn:") && !strings.Contains(rule, "--warn: var(--state-waiting);") {
			t.Errorf("AC5: %s theme sets --warn apart from --state-waiting, so the dot's contrast is not the one checked: %s", theme, rule)
		}
	}
	if !strings.Contains(block(t, tokens, ":root"), "--warn: var(--state-waiting);") {
		t.Error("AC5: --warn is not --state-waiting, so the dot's contrast is not the one checked")
	}
	for theme, p := range map[string]map[string]string{"light": light, "dark": dark} {
		for _, fg := range []string{"--ink", "--muted"} {
			for _, bg := range []string{"--bg", "--panel"} {
				if c := contrast(p[fg], p[bg]); c < 4.5 {
					t.Errorf("AC5: %s notice text %s on %s is %.2f:1, below WCAG AA 4.5:1", theme, fg, bg, c)
				}
			}
		}
		if c := contrast(p["--state-waiting"], p["--bg"]); c < 3 {
			t.Errorf("AC5: %s status dot on --bg is %.2f:1, below 3:1", theme, c)
		}
	}
}
