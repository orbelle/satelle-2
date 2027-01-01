package browsertest

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
)

const (
	patience       = 30 * time.Second
	networkChanged = "net::ERR_NETWORK_CHANGED"
)

type Chromium struct {
	t       testing.TB
	out     *os.File
	answers chan answer
	last    int
	session string
	lost    atomic.Bool
}

type answer struct {
	Method string
	Params struct{ ErrorText string }
	ID     int
	Result json.RawMessage
	Error  *struct{ Message string }
}

const Unreadable = `(() => {
	const canvas = document.createElement('canvas');
	canvas.width = canvas.height = 1;
	const ink = canvas.getContext('2d', {willReadFrequently: true});
	const light = () => {
		const [r, g, b] = Array.from(ink.getImageData(0, 0, 1, 1).data).map(v => v / 255).map(v => v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
		return 0.2126 * r + 0.7152 * g + 0.0722 * b;
	};
	const fill = colour => { ink.fillStyle = colour; ink.fillRect(0, 0, 1, 1); };
	const bad = [];
	for (const e of document.querySelectorAll('%s')) {
		if (![...e.childNodes].some(n => n.nodeType === 3 && n.textContent.trim())) continue;
		const over = [];
		for (let up = e; up; up = up.parentElement) over.unshift(getComputedStyle(up).backgroundColor);
		over.forEach(fill);
		const under = light();
		fill(getComputedStyle(e).color);
		const text = light();
		const ratio = (Math.max(text, under) + 0.05) / (Math.min(text, under) + 0.05);
		if (ratio < 4.5) bad.push(e.className + ' ' + e.textContent.trim() + ' ' + ratio.toFixed(2));
	}
	return bad;
})()`

const settled = `(document.readyState === 'complete' && (window.settled ||= !document.querySelector('[autofocus]') ||
	document.activeElement !== document.body || Boolean(document.querySelector(':target'))))`

func Program() (string, error) {
	if named := os.Getenv("SATELLE_TEST_BROWSER"); named != "" {
		return exec.LookPath(named)
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("no Chromium is on PATH")
}

func NewChromium(t testing.TB, switches ...string) *Chromium {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("this test needs a Chromium: %v. Install one, or set SATELLE_TEST_BROWSER to its program", err)
		}
	}
	path, err := Program()
	must(err)
	home, err := os.MkdirTemp("", "chromium")
	must(err)
	t.Cleanup(func() { os.RemoveAll(home) })
	theirIn, out, err := os.Pipe()
	must(err)
	in, theirOut, err := os.Pipe()
	must(err)
	cmd := exec.Command(path, append(switches, "--headless=new", "--remote-debugging-pipe", "--user-data-dir="+home, "--no-sandbox", "--no-first-run",
		"--no-default-browser-check", "--disable-background-networking", "--disable-component-update", "--disable-extensions", "--disable-gpu",
		"--disable-dev-shm-usage", "--hide-scrollbars", "about:blank")...)
	cmd.Dir, cmd.Env = home, append(os.Environ(), "TMPDIR=.")
	cmd.ExtraFiles = []*os.File{theirIn, theirOut}
	must(cmd.Start())
	theirIn.Close()
	theirOut.Close()
	c := &Chromium{t: t, out: out, answers: make(chan answer, 1)}
	go c.listen(in)
	t.Cleanup(func() {
		out.Write([]byte(`{"id":-1,"method":"Browser.close"}` + "\x00"))
		stop := time.AfterFunc(5*time.Second, func() { cmd.Process.Kill() })
		cmd.Wait()
		stop.Stop()
		out.Close()
	})
	c.Tab()
	return c
}

func (c *Chromium) Tab() (back func()) {
	c.t.Helper()
	before := c.session
	c.session = ""
	var made struct{ TargetID, SessionID string }
	c.call("Target.createTarget", map[string]any{"url": "about:blank"}, &made)
	c.call("Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}, &made)
	c.session = made.SessionID
	c.call("Network.enable", map[string]any{}, nil)
	return func() {
		c.t.Helper()
		c.session = before
		c.call("Page.bringToFront", map[string]any{}, nil)
	}
}

func (c *Chromium) listen(in *os.File) {
	defer in.Close()
	defer close(c.answers)
	for r := bufio.NewReader(in); ; {
		text, err := r.ReadBytes(0)
		if err != nil {
			return
		}
		var a answer
		if json.Unmarshal(bytes.TrimSuffix(text, []byte{0}), &a) != nil {
			continue
		}
		if a.Method == "Network.loadingFailed" && a.Params.ErrorText == networkChanged {
			c.lost.Store(true)
		}
		if a.ID > 0 {
			c.answers <- a
		}
	}
}

func (c *Chromium) try(method string, params, result any) error {
	c.last++
	message := map[string]any{"id": c.last, "method": method, "params": params}
	if c.session != "" {
		message["sessionId"] = c.session
	}
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if _, err := c.out.Write(append(data, 0)); err != nil {
		return err
	}
	select {
	case a, ok := <-c.answers:
		switch {
		case !ok:
			return errors.New("the browser ended")
		case a.ID != c.last:
			return fmt.Errorf("the browser answered %d and not %d", a.ID, c.last)
		case a.Error != nil:
			return errors.New(a.Error.Message)
		case result == nil:
			return nil
		}
		return json.Unmarshal(a.Result, result)
	case <-time.After(patience):
		return errors.New("the browser does not answer")
	}
}

func (c *Chromium) call(method string, params, result any) {
	c.t.Helper()
	if err := c.try(method, params, result); err != nil {
		c.t.Fatalf("chromium: %s: %v", method, err)
	}
}

func (c *Chromium) evaluate(script string, out any) error {
	var said struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	if err := c.try("Runtime.evaluate", map[string]any{"expression": script, "returnByValue": true, "awaitPromise": true}, &said); err != nil {
		return err
	}
	if e := said.ExceptionDetails; e != nil {
		return errors.New(cmp.Or(e.Exception.Description, e.Text))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(said.Result.Value, out)
}

func (c *Chromium) Run(script string, out any) {
	c.t.Helper()
	if err := c.evaluate(script, out); err != nil {
		c.t.Fatalf("chromium: %s: %v", script, err)
	}
}

func (c *Chromium) Wait(script string) {
	c.t.Helper()
	c.Await("!document.querySelector('[data-loading]') && (" + script + ")")
}

func (c *Chromium) Await(script string) {
	c.t.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(20 * time.Millisecond) {
		ready := false
		err := c.evaluate(settled+" && Boolean("+script+")", &ready)
		if ready {
			return
		}
		if time.Now().After(end) {
			at := ""
			c.evaluate("document.URL", &at)
			c.t.Fatalf("chromium: at %s it is never so that %s: %v", at, script, err)
		}
	}
}

func (c *Chromium) Open(url string) {
	c.t.Helper()
	c.Goes(url)
	c.Wait("true")
}

func (c *Chromium) Goes(url string) {
	c.t.Helper()
	for end := time.Now().Add(patience); ; c.call("Page.navigate", map[string]any{"url": "about:blank"}, nil) {
		c.lost.Store(false)
		var opened struct{ ErrorText string }
		c.call("Page.navigate", map[string]any{"url": url}, &opened)
		again := time.Now().Before(end)
		if again && opened.ErrorText == networkChanged {
			continue
		}
		if opened.ErrorText != "" {
			c.t.Fatalf("chromium: %s: %s", url, opened.ErrorText)
		}
		c.Await("document.URL !== 'about:blank'")
		if !again || !c.lost.Load() {
			return
		}
	}
}

func (c *Chromium) Before(script string) {
	c.t.Helper()
	c.call("Page.enable", map[string]any{}, nil)
	c.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": script}, nil)
}

func (c *Chromium) Look(width, height int, scheme, motion string) {
	c.t.Helper()
	c.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": false}, nil)
	c.call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
		{"name": "prefers-color-scheme", "value": scheme}, {"name": "prefers-reduced-motion", "value": motion}}}, nil)
}

func (c *Chromium) middle(selector string) (at struct{ X, Y float64 }) {
	c.t.Helper()
	name, err := json.Marshal(selector)
	if err != nil {
		c.t.Fatal(err)
	}
	c.Run(fmt.Sprintf(`(() => { const e = document.querySelector(%s); e.scrollIntoView({block: 'center', behavior: 'instant'});
		const r = e.getClientRects()[0]; return {X: r.x + r.width / 2, Y: r.y + r.height / 2}; })()`, name), &at)
	return at
}

func (c *Chromium) Click(selector string) {
	c.t.Helper()
	at := c.middle(selector)
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		c.call("Input.dispatchMouseEvent", map[string]any{"type": kind, "x": at.X, "y": at.Y, "button": "left", "clickCount": 1}, nil)
	}
}

func (c *Chromium) Tap(selector string) {
	c.t.Helper()
	at := c.middle(selector)
	c.call("Input.dispatchTouchEvent", map[string]any{"type": "touchStart", "touchPoints": []map[string]float64{{"x": at.X, "y": at.Y}}}, nil)
	c.call("Input.dispatchTouchEvent", map[string]any{"type": "touchEnd", "touchPoints": []any{}}, nil)
}

func (c *Chromium) Hover(selector string) {
	c.t.Helper()
	at := c.middle(selector)
	c.call("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": at.X, "y": at.Y}, nil)
}

func (c *Chromium) Press(key string) {
	c.t.Helper()
	press := map[string]any{"type": "keyDown", "key": key, "code": key}
	switch key {
	case "Enter":
		press["windowsVirtualKeyCode"], press["text"] = 13, "\r"
	case "Space":
		press["windowsVirtualKeyCode"], press["key"], press["text"] = 32, " ", " "
	case "Tab":
		press["windowsVirtualKeyCode"] = 9
	case "Escape":
		press["windowsVirtualKeyCode"] = 27
	case "ArrowUp":
		press["windowsVirtualKeyCode"] = 38
	case "ArrowDown":
		press["windowsVirtualKeyCode"] = 40
	default:
		c.t.Fatalf("chromium: this browser does not press %q", key)
	}
	c.call("Input.dispatchKeyEvent", press, nil)
	delete(press, "text")
	press["type"] = "keyUp"
	c.call("Input.dispatchKeyEvent", press, nil)
}

func (c *Chromium) Type(text string) {
	c.t.Helper()
	c.call("Input.insertText", map[string]any{"text": text}, nil)
}

func (c *Chromium) Copy(kinds map[string][]byte) {
	c.t.Helper()
	c.call("Browser.grantPermissions", map[string]any{"permissions": []string{"clipboardReadWrite", "clipboardSanitizedWrite"}}, nil)
	data, err := json.Marshal(kinds)
	if err != nil {
		c.t.Fatal(err)
	}
	c.Run(fmt.Sprintf(`navigator.clipboard.write([new ClipboardItem(Object.fromEntries(Object.entries(%s).map(([kind, text]) =>
		[kind, new Blob([Uint8Array.from(atob(text), c => c.charCodeAt(0))], {type: kind})])))]).then(() => true)`, data), nil)
}

func (c *Chromium) Paste() {
	c.t.Helper()
	press := map[string]any{"type": "rawKeyDown", "key": "v", "code": "KeyV", "windowsVirtualKeyCode": 86, "modifiers": 2, "commands": []string{"paste"}}
	c.call("Input.dispatchKeyEvent", press, nil)
	delete(press, "commands")
	press["type"] = "keyUp"
	c.call("Input.dispatchKeyEvent", press, nil)
}

func (c *Chromium) Drop(selector string, paths ...string) {
	c.t.Helper()
	at := c.middle(selector)
	for _, kind := range []string{"dragEnter", "dragOver", "drop"} {
		c.call("Input.dispatchDragEvent", map[string]any{"type": kind, "x": at.X, "y": at.Y,
			"data": map[string]any{"items": []any{}, "files": paths, "dragOperationsMask": 1}}, nil)
	}
}

func (c *Chromium) Choose(selector string, paths ...string) {
	c.t.Helper()
	name, err := json.Marshal(selector)
	if err != nil {
		c.t.Fatal(err)
	}
	var found struct{ Result struct{ ObjectID string } }
	c.call("Runtime.evaluate", map[string]any{"expression": fmt.Sprintf("document.querySelector(%s)", name)}, &found)
	c.call("DOM.setFileInputFiles", map[string]any{"files": paths, "objectId": found.Result.ObjectID}, nil)
}

type Heard struct{ Role, Name string }

func (c *Chromium) Heard() (all []Heard) {
	c.t.Helper()
	var tree struct {
		Nodes []struct {
			Ignored    bool
			Role, Name struct{ Value any }
		}
	}
	c.call("Accessibility.getFullAXTree", map[string]any{}, &tree)
	for _, n := range tree.Nodes {
		if !n.Ignored {
			all = append(all, Heard{fmt.Sprint(n.Role.Value), fmt.Sprint(n.Name.Value)})
		}
	}
	return all
}

func (c *Chromium) Layouts() int {
	c.t.Helper()
	var got struct {
		Metrics []struct {
			Name  string
			Value float64
		}
	}
	c.call("Performance.enable", map[string]any{}, nil)
	c.call("Performance.getMetrics", map[string]any{}, &got)
	for _, m := range got.Metrics {
		if m.Name == "LayoutCount" {
			return int(m.Value)
		}
	}
	c.t.Fatal("chromium: this browser does not count its layouts")
	return 0
}

func (c *Chromium) Scripts(on bool) {
	c.t.Helper()
	c.call("Emulation.setScriptExecutionDisabled", map[string]any{"value": !on}, nil)
}

func (c *Chromium) Zone(id string) {
	c.t.Helper()
	c.call("Emulation.setTimezoneOverride", map[string]any{"timezoneId": id}, nil)
}

func (c *Chromium) Shoot(path string) {
	c.t.Helper()
	c.shoot(path, map[string]any{"format": "png"})
}

func (c *Chromium) ShootOf(selector, path string) {
	c.t.Helper()
	name, err := json.Marshal(selector)
	if err != nil {
		c.t.Fatal(err)
	}
	var clip map[string]float64
	c.Run(fmt.Sprintf(`(() => { const r = document.querySelector(%s).getBoundingClientRect();
		return {x: Math.round(r.x + scrollX), y: Math.round(r.y + scrollY), width: Math.round(r.width), height: Math.round(r.height), scale: 1}; })()`, name), &clip)
	c.shoot(path, map[string]any{"format": "png", "clip": clip, "captureBeyondViewport": true})
}

func (c *Chromium) shoot(path string, how map[string]any) {
	c.t.Helper()
	var shot struct{ Data []byte }
	c.call("Page.captureScreenshot", how, &shot)
	if err := os.WriteFile(path, shot.Data, 0o644); err != nil {
		c.t.Fatal(err)
	}
}
