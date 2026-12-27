package pages_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	picked   = `.attach input[type=file]`
	lineText = `[...document.querySelectorAll('.added li')].map(e => e.textContent)`
	heard    = `document.querySelector('.attach [role=status]').textContent`
)

type upload struct {
	fields map[string][]string
	files  map[string][]byte
}

type sheet struct {
	*browsertest.Chromium
	w    *world
	base string

	mu    sync.Mutex
	asked int
	came  []upload
}

func (w *world) keeps() {
	open := site
	open.Files = true
	w.handler = pages.New(w.source, open, pages.Kept)
	w.source.beat(cloud.Host{ID: 1, Machine: "attic", Prime: true, Seen: time.Now(), Attachments: true})
}

func (w *world) sheet() *sheet {
	w.t.Helper()
	s := &sheet{w: w}
	mux := http.NewServeMux()
	mux.Handle(assets.Prefix, assets.Handler())
	mux.HandleFunc("/f/", func(rw http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.Method == http.MethodPost {
			s.asked++
			if err := r.ParseMultipartForm(1 << 20); err == nil {
				got := upload{r.MultipartForm.Value, map[string][]byte{}}
				w.source.files = nil
				for _, f := range r.MultipartForm.File[pages.FilesField] {
					if f.Filename == "" {
						continue
					}
					content, _ := f.Open()
					got.files[f.Filename], _ = io.ReadAll(content)
					w.source.files = append(w.source.files, ledger.Attachment{Name: f.Filename, Type: f.Header.Get("Content-Type"), Size: f.Size, SHA256: strings.Repeat("a", 64)})
				}
				s.came = append(s.came, got)
			}
		}
		w.handler.ServeHTTP(rw, r)
	})
	ts := httptest.NewServer(mux)
	w.t.Cleanup(ts.Close)
	s.base = ts.URL
	s.Chromium = browsertest.NewChromium(w.t)
	s.Look(1200, 1000, "light", "reduce")
	return s
}

func (s *sheet) shows(path string) {
	s.w.t.Helper()
	s.Open(s.base + path)
	s.Wait("document.activeElement.matches('.item-title')")
}

func (s *sheet) sent() (posts int, all []upload) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked, slices.Clone(s.came)
}

func (s *sheet) lists(when string, want ...string) {
	s.w.t.Helper()
	var got []string
	s.Run(lineText, &got)
	if !slices.Equal(got, want) {
		s.w.t.Errorf("%s the form lists %q, and not %q", when, got, want)
	}
}

func dots(t *testing.T, side int) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, side, side))
	for i := range side {
		picture.Set(i, i, color.RGBA{200, 30, 30, 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func onDisk(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAPictureIsPastedIntoTheAnswerOfEveryKindOfAction(t *testing.T) {
	t.Parallel()
	w := asksEverywhere(t)
	w.asks("sto_do", valued(errand, "PAPER"))
	w.asks("sto_allow", permit)
	asked, err := strconv.ParseUint(w.reply("sto_gate", "Yes").fields.Get("for"), 10, 64)
	w.must(err)
	w.keeps()
	s := w.sheet()
	for _, id := range []string{"sto_action", "sto_do", "sto_allow", "sto_gate", "sto_limbo", "sto_cove", "sto_porch"} {
		s.shows(needs + "?open=" + id)
		s.Click(".reply textarea")
		s.Copy(map[string][]byte{"image/png": dots(t, 40)})
		s.Paste()
		s.Wait("document.querySelector('.added canvas:not([hidden])')")
		s.Copy(map[string][]byte{"text/plain": []byte("as before"), "image/png": dots(t, 40)})
		s.Paste()
		s.Wait("document.querySelector('.reply textarea').value === 'as before'")
		var lines []string
		if s.Run(lineText, &lines); len(lines) != 1 || !strings.HasPrefix(lines[0], "image.png") {
			t.Errorf("after a picture and words were pasted, %s lists %q", id, lines)
		}
	}
	w.source.acts = []cloud.Act{{ID: "act_" + strings.Repeat("a", 32), By: "Claude for ann", Proposed: "Claude for ann", What: cloud.ActAnswer, About: "sto_gate", For: asked, Answer: cloud.Yes, Reason: "it is good", Made: time.Now()}}
	s.shows(home + "acts/" + w.source.acts[0].ID)
	s.Click(".write textarea")
	s.Copy(map[string][]byte{"image/png": dots(t, 40)})
	s.Paste()
	s.Wait("document.querySelector('.added canvas:not([hidden])')")
}

func TestFilesAreChosenAndDroppedAndAddUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	s := w.sheet()
	s.shows(needs + "?open=sto_1")
	picture, words := onDisk(t, "shot.png", dots(t, 40)), onDisk(t, "notes.txt", []byte("dry ink"))
	s.Choose(picked, words)
	s.Wait(lineText + ".length === 1")
	s.Choose(picked, picture, words)
	s.Wait(lineText + ".length === 3")
	s.Drop(".item-title", picture)
	s.Wait(lineText + ".length === 4")
	s.Drop(".action .tags", picture)
	s.Wait(lineText + ".length === 5")
	size := sizeOf(dots(t, 40))
	s.lists("after two choices and two drops", "notes.txt7 bytesTake out", "shot.png"+size+"Take out", "notes (2).txt7 bytesTake out", "shot (2).png"+size+"Take out", "shot (3).png"+size+"Take out")
	s.Drop(".to-items", picture)
	s.Drop(".action .field", t.TempDir())
	s.Wait(heard + " === 'A folder cannot be added.'")
	s.lists("after a drop beside the action and a folder", "notes.txt7 bytesTake out", "shot.png"+size+"Take out", "notes (2).txt7 bytesTake out", "shot (2).png"+size+"Take out", "shot (3).png"+size+"Take out")
	s.Click(".reply textarea")
	s.Type("see the files")
	s.Click(".reply button[value=choose], .reply p button[type=submit]")
	s.Wait("!document.querySelector('.reply')")
	_, came := s.sent()
	if len(came) != 1 || len(came[0].files) != 5 || !bytes.Equal(came[0].files["shot (2).png"], dots(t, 40)) || string(came[0].files["notes.txt"]) != "dry ink" || came[0].fields["reason"][0] != "see the files" {
		t.Errorf("the answer came as %+v", came)
	}
}

func sizeOf(content []byte) string { return fmt.Sprintf("%d bytes", len(content)) }

func TestAddedFilesAreShownTakenOutAndKeptThroughARefresh(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	s := w.sheet()
	s.shows(needs + "?open=sto_1")
	s.Choose(picked, onDisk(t, "shot.png", dots(t, 40)), onDisk(t, "large.bin", make([]byte, 3<<19)), onDisk(t, "notes.txt", []byte("dry ink")))
	s.Wait("document.querySelector('.added canvas:not([hidden])')")
	size := sizeOf(dots(t, 40))
	s.lists("once chosen", "shot.png"+size+"Take out", "large.bin1.5 MiBTake out", "notes.txt7 bytesTake out")
	s.Click(".added li:nth-child(2) button")
	s.Wait(lineText + ".length === 2")
	s.Run("document.activeElement.blur()", nil)
	w.asks("sto_3", permit)
	s.Click("#refresh button")
	s.Wait("document.querySelector('.to-items a[rel]') && document.querySelector('.views a[href$=\"/needs\"] .count').textContent === '2'")
	s.lists("after a refresh", "shot.png"+size+"Take out", "notes.txt7 bytesTake out")
	var held []string
	if s.Run("[...document.querySelector('"+picked+"').files].map(f => f.name)", &held); !slices.Equal(held, []string{"shot.png", "notes.txt"}) {
		t.Errorf("after a refresh the form would send %q", held)
	}
}

func TestNothingIsSentBeforeTheAnswerIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	s := w.sheet()
	s.shows(needs + "?open=sto_1")
	s.Run("window.asks = []; const get = window.fetch; window.fetch = (at, how) => { asks.push(((how || {}).method || 'GET') + ' ' + at); return get(at, how); }", nil)
	s.Choose(picked, onDisk(t, "shot.png", dots(t, 40)))
	s.Wait("document.querySelector('.added canvas:not([hidden])')")
	s.Click(".added button")
	s.Choose(picked, onDisk(t, "shot.png", dots(t, 40)))
	s.Wait(lineText + ".length === 1")
	s.Click("#refresh button")
	s.Wait("asks.length && !document.querySelector('#refresh button[aria-disabled]')")
	if posts, _ := s.sent(); posts != 0 {
		t.Errorf("before the answer was sent, the server was posted to %d times", posts)
	}
	s.Click(".reply textarea")
	s.Type("this one")
	s.Click(".reply p button[type=submit]")
	s.Wait("!document.querySelector('.reply')")
	if posts, came := s.sent(); posts != 1 || len(came) != 1 || len(came[0].files) != 1 || len(w.source.acts) != 1 || len(w.source.acts[0].Attachments) != 1 {
		t.Errorf("the answer was posted %d times as %+v, and stored as %+v", posts, came, w.source.acts)
	}
}

func TestTheFormSaysWhichFileIsTooManyOrTooLargeBeforeItSends(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	s := w.sheet()
	s.shows(needs + "?open=sto_1")
	s.Choose(picked, onDisk(t, "whole.bin", make([]byte, cloud.AttachmentMost)), onDisk(t, "huge.bin", make([]byte, cloud.AttachmentMost+1)))
	s.Wait(heard + " === 'Added whole.bin. 1 of 10. Not added, larger than 10 MiB: huge.bin.'")
	s.lists("with a file that is too large", "whole.bin10 MiBTake out")
	s.Click(".added button")
	var paths []string
	for n := range cloud.AttachmentsMost + 1 {
		paths = append(paths, onDisk(t, fmt.Sprintf("%02d.txt", n+1), []byte("x")))
	}
	s.Choose(picked, paths...)
	s.Wait(heard + ".endsWith('10 of 10. Not added, more than 10 files: 11.txt.')")
	s.Wait("document.querySelector('" + picked + "').files.length === 10 && " + lineText + ".length === 10")
	if posts, _ := s.sent(); posts != 0 {
		t.Errorf("the server was posted to %d times", posts)
	}
}

func TestFilesAreAddedWithTheKeyboardOnANarrowScreenAndHeard(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	s := w.sheet()
	s.shows(needs + "?open=sto_1")
	long := strings.Repeat("a-long-name-", 12) + ".png"
	for _, scheme := range []string{"light", "dark"} {
		s.Look(360, 740, scheme, "reduce")
		s.shows(needs + "?open=sto_1")
		s.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		s.Run("document.querySelector('.reply textarea').focus()", nil)
		s.Press("Tab")
		s.Wait("document.activeElement.matches('" + picked + "')")
		s.Choose(picked, onDisk(t, long, dots(t, 40)), onDisk(t, "notes.txt", []byte("dry ink")))
		s.Wait("document.querySelector('.added canvas:not([hidden])')")
		s.Wait(heard + " === 'Added " + long + ", notes.txt. 2 of 10.'")
		if all := s.Heard(); !slices.Contains(all, browsertest.Heard{Role: "button", Name: "Take out notes.txt"}) || !slices.ContainsFunc(all, func(h browsertest.Heard) bool { return h.Role == "status" }) ||
			!slices.ContainsFunc(all, func(h browsertest.Heard) bool { return strings.HasPrefix(h.Name, "Pictures and files") }) {
			t.Errorf("a screen reader hears %+v", all)
		}
		var wide []string
		s.Run("[...document.querySelectorAll('.attach, .attach *')].filter(e => e.getBoundingClientRect().right > innerWidth).map(e => e.outerHTML).concat(document.documentElement.scrollWidth > innerWidth ? ['the page'] : [])", &wide)
		var faint []string
		s.Run(fmt.Sprintf(browsertest.Unreadable, ".attach *"), &faint)
		if len(wide) != 0 || len(faint) != 0 {
			t.Errorf("at 360 pixels, %s: too wide are %q, and not readable are %q", scheme, wide, faint)
		}
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			s.ShootOf(".action", filepath.Join(dir, "attach-"+scheme+".png"))
		}
		s.Press("Tab")
		s.Wait("document.activeElement.getAttribute('aria-label') === 'Take out " + long + "'")
		s.Press("Enter")
		s.Wait(heard + " === 'Taken out " + long + ". 1 of 10.' && document.activeElement.getAttribute('aria-label') === 'Take out notes.txt'")
		s.Press("Space")
		s.Wait(heard + " === 'Taken out notes.txt. 0 of 10.' && document.activeElement.matches('" + picked + "')")
	}
}

func TestAFileIsSentWithoutScripts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	s := w.sheet()
	s.Scripts(false)
	s.shows(needs + "?open=sto_1")
	s.Choose(picked, onDisk(t, "shot.png", dots(t, 40)))
	s.Click(".reply textarea")
	s.Type("as shown")
	s.Click(".reply p button[type=submit]")
	s.Wait("!document.querySelector('.reply')")
	if _, came := s.sent(); len(came) != 1 || !bytes.Equal(came[0].files["shot.png"], dots(t, 40)) || came[0].fields["reason"][0] != "as shown" {
		t.Errorf("without scripts the answer came as %+v", came)
	}
}

func TestAMessageToTheOrchestratorTakesPicturesAndFilesAsAnAnswerDoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	s := w.sheet()
	const (
		story   = listed + "/sto_1"
		field   = "form.message textarea"
		files   = "form.message " + picked
		inForm  = `[...document.querySelectorAll('form.message .added li')].map(e => e.textContent)`
		said    = `document.querySelector('form.message .attach [role=status]').textContent`
		pasting = "document.querySelector('form.message .added canvas:not([hidden])')"
	)
	size := sizeOf(dots(t, 40))
	for _, scheme := range []string{"light", "dark"} {
		s.Look(360, 740, scheme, "reduce")
		s.Open(s.base + story)
		s.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		s.Click(field)
		s.Type("see the picture")
		s.Copy(map[string][]byte{"image/png": dots(t, 40)})
		s.Paste()
		s.Wait(pasting)
		s.Choose(files, onDisk(t, strings.Repeat("a-long-name-", 12)+".txt", []byte("dry ink")))
		s.Wait(inForm + ".length === 2")
		var wide, faint []string
		s.Run("[...document.querySelectorAll('form.message, form.message *')].filter(e => e.getBoundingClientRect().right > innerWidth).map(e => e.outerHTML).concat(document.documentElement.scrollWidth > innerWidth ? ['the page'] : [])", &wide)
		s.Run(fmt.Sprintf(browsertest.Unreadable, "form.message *"), &faint)
		if len(wide) != 0 || len(faint) != 0 {
			t.Errorf("at 360 pixels, %s: too wide are %q, and not readable are %q", scheme, wide, faint)
		}
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			s.ShootOf("#messages", filepath.Join(dir, "message-"+scheme+".png"))
		}
	}

	s.Look(1200, 1000, "light", "reduce")
	s.Open(s.base + story)
	s.Click(field)
	s.Type("see the picture")
	s.Copy(map[string][]byte{"image/png": dots(t, 40)})
	s.Paste()
	s.Wait(pasting)
	s.Choose(files, onDisk(t, "notes.txt", []byte("dry ink")), onDisk(t, "huge.bin", make([]byte, cloud.AttachmentMost+1)))
	s.Wait(said + " === 'Added notes.txt. 2 of 10. Not added, larger than 10 MiB: huge.bin.'")
	s.Drop(field, onDisk(t, "shot.png", dots(t, 40)))
	s.Wait(inForm + ".length === 3")
	var pasted int
	s.Run("document.querySelector('"+files+"').files[0].size", &pasted)
	first := fmt.Sprintf("image.png%d bytesTake out", pasted)
	s.lists("after a paste, a choice and a drop", first, "notes.txt7 bytesTake out", "shot.png"+size+"Take out")
	var many []string
	for n := range cloud.AttachmentsMost - 2 {
		many = append(many, onDisk(t, fmt.Sprintf("%02d.txt", n+1), []byte("x")))
	}
	s.Choose(files, many...)
	s.Wait(said + ".endsWith('10 of 10. Not added, more than 10 files: 08.txt.')")
	for range cloud.AttachmentsMost - 3 {
		s.Click("form.message .added li:last-child button")
	}
	s.Click("form.message .added li:nth-child(2) button")
	s.Wait(inForm + ".length === 2")
	var others int
	if s.Run("document.querySelectorAll('.action .added li').length", &others); others != 0 {
		t.Errorf("the form of the action lists %d files of the message", others)
	}
	s.Run("document.activeElement.blur()", nil)
	w.asks("sto_3", permit)
	s.Click("#refresh button")
	s.Wait("document.querySelector('.views a[href$=\"/needs\"] .count').textContent === '2'")
	s.lists("after a refresh", first, "shot.png"+size+"Take out")
	if posts, _ := s.sent(); posts != 0 {
		t.Errorf("before the message was sent, the server was posted to %d times", posts)
	}
	s.Click("form.message button[type=submit]")
	s.Wait("location.pathname + location.hash === '" + story + "#messages' && document.querySelectorAll('article.message .came li').length === 2")
	posts, came := s.sent()
	if posts != 1 || len(came) != 1 || len(came[0].files) != 2 || len(came[0].files["image.png"]) != pasted || !bytes.Equal(came[0].files["shot.png"], dots(t, 40)) {
		t.Errorf("the message was posted %d times as %+v", posts, came)
	}
	if len(w.source.acts) != 1 || w.last().What != cloud.ActTell || w.last().Reason != "see the picture" || len(w.last().Attachments) != 2 {
		t.Errorf("stored are %+v", w.source.acts)
	}
}

func TestAnAttachmentIsTakenAwayByKeyboardAndWithoutScripts(t *testing.T) {
	t.Parallel()
	for _, scripts := range []bool{true, false} {
		w := newWorld(t)
		n := w.asks("sto_1", choosing)
		w.keeps()
		a := cloud.Act{ID: idOf(1), By: "ann", What: cloud.ActReply, About: "sto_1", For: n, Answer: "1", Reason: "it hangs askew", Made: time.Now(), Attachments: []ledger.Attachment{came("the door.png", "image/png", 3), came("notes.txt", "text/plain", 7)}}
		w.source.acts = []cloud.Act{a}
		s := w.sheet()
		s.Scripts(scripts)
		s.Open(s.base + listed + "/sto_1")
		var name string
		s.Run("document.querySelector('.came summary').getAttribute('aria-label')", &name)
		if name != "Take away the door.png" {
			t.Errorf("the button is called %q", name)
		}
		s.Run("document.querySelector('.came summary').focus()", nil)
		s.Press("Enter")
		s.Wait("document.querySelector('.came details').open")
		var question string
		s.Run("document.querySelector('.came details p').innerText", &question)
		if question != "Take the door.png away? Its content cannot be brought back. Work that has it already may have read it." {
			t.Errorf("the question is %q", question)
		}
		if posts, _ := s.sent(); posts != 0 {
			t.Error("the question alone sends something")
		}
		s.Press("Tab")
		s.Wait("document.activeElement.matches('.came details form button')")
		s.Press("Enter")
		s.Wait("document.querySelectorAll('.came summary').length === 1 && document.body.innerText.includes('taken away by ann')")
		if posts, _ := s.sent(); posts != 1 || len(w.source.detaches) != 1 || w.source.detaches[0].At != "the door.png" {
			t.Errorf("with scripts %t it is sent %d times: %+v", scripts, posts, w.source.detaches)
		}
	}
}
