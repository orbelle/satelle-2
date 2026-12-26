package integration

import (
	"bytes"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (w *world) serveWithFiles() {
	w.t.Helper()
	w.db, w.issuer, w.contents = cloudtest.Empty(w.t), oidctest.New(w.t, "satelle", "provider-secret-1"), blobtest.New(w.t)
	server := w.pages(&service{Address: testutil.Hold(w.t)})
	server.env = slices.DeleteFunc(server.env, func(kv string) bool { return strings.HasPrefix(kv, tellsTheHub) })
	w.services = []*service{server}
	server.start()
	w.signsInAt(server)
}

func TestAPictureThatIsPastedIntoAnAnswerReachesTheWorkThatGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveWithFiles()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{
		"scripts/add": "#!/bin/sh\nset -eu\nif [ -z \"${SATELLE_REPLY:-}\" ]; then\n\tcat \"$SATELLE_FACTORY/.satelle/scripts/action.toml\" > \"$SATELLE_ACTION\"\n\texit 0\nfi\n" +
			"cp \"$(sed -n 's/.*\"File\": *\"\\([^\"]*\\)\".*/\\1/p' \"$SATELLE_ATTACHMENTS\")\" door.png\necho \"$SATELLE_REPLY_NOTE\" > note\ngit add door.png note\ngit commit -q -m added\n",
		"scripts/action.toml": "kind = \"do\"\ntitle = \"Show the door\"\nreason = \"Only a person sees it\"\nsteps = [\"Take a picture of it\"]\n",
	})
	m.works()
	id := m.raise("A door", "Dear reader\nmake letter kind | kinder")
	c := browsertest.NewChromium(t)
	w.issuer.SignIn(oidctest.Identity{Subject: cloudtest.Ann.Subject, Email: cloudtest.Ann.Email, EmailVerified: true})
	c.Open(w.server + "/auth/login?" + url.Values{"to": {"/device"}}.Encode())
	c.Wait("location.pathname === '/device'")
	at := "/f/trial/needs?open=" + id
	w.await("the page asks for the picture, and takes files", func() bool {
		body := w.item(at).Body
		return strings.Contains(body, "Show the door") && strings.Contains(body, `type="file"`)
	})
	c.Open(w.server + at)
	c.Run(`new Promise(done => {
		const canvas = document.createElement('canvas');
		canvas.width = canvas.height = 64;
		canvas.getContext('2d').fillRect(8, 8, 40, 50);
		canvas.toBlob(picture => picture.arrayBuffer().then(content => { window.drawn = btoa(String.fromCharCode(...new Uint8Array(content))); done(true); }));
	})`, nil)
	var picture, pasted []byte
	c.Run("window.drawn", &picture)
	c.Copy(map[string][]byte{"image/png": picture})
	c.Click(".reply textarea")
	c.Type("it hangs askew")
	c.Paste()
	c.Wait("document.querySelector('.added canvas:not([hidden])')")
	c.Run("document.querySelector('.attach input').files[0].arrayBuffer().then(content => btoa(String.fromCharCode(...new Uint8Array(content))))", &pasted)
	c.Click(".reply button[value=done]")
	c.Wait("!document.querySelector('.reply textarea')")

	w.await("the story ends", func() bool { return m.ended(id) })
	made := git(t, m.factory, "log", "--all", "--format=%H", "--", "door.png")
	if got, err := fixtureCommand(t, "git", "-C", m.factory, "show", made+":door.png").Output(); err != nil || len(pasted) == 0 || !bytes.Equal(got, pasted) {
		t.Errorf("the work had %d bytes, and %d were pasted: %v", len(got), len(pasted), err)
	}
	if got := git(t, m.factory, "show", made+":note"); got != "it hangs askew" {
		t.Errorf("the words that came with the picture are %q", got)
	}
	c.Open(w.server + "/f/trial/stories/" + id)
	c.Wait("[...document.querySelectorAll('.came img')].some(e => (e.scrollIntoView(), e.complete && e.naturalWidth === 64))")

	c.Run("document.querySelector('.came summary').focus()", nil)
	c.Press("Enter")
	c.Wait("document.querySelector('.came details').open")
	c.Click(".came details button")
	c.Wait("document.body.innerText.includes('taken away by ann at ') && !document.querySelector('.came img')")
	if held := w.contents.Held(); len(held) != 0 {
		t.Errorf("after the picture was taken away the store holds %d", len(held))
	}
	w.await("the ledger has it", func() bool {
		return slices.ContainsFunc(m.log(), func(e entry) bool { return e.Item == id && e.Did == "attachment.removed" && e.Actor == "ann" })
	})
	c.Wait("document.body.innerText.includes('taken away by ann at ') && !document.body.innerText.includes('No machine has recorded it yet')")
	answer := ""
	for line := range strings.Lines(m.ok("log", id)) {
		if strings.Contains(line, "with attachment") {
			answer = strings.Fields(line)[0]
		}
	}
	if said, err := m.satelle("attachment", answer, "image.png", filepath.Join(m.home, "again.png")); err == nil || !strings.Contains(said, "was taken away by ann") {
		t.Errorf("the attachment of %q is given again: %v\n%s", answer, err, said)
	}
}
