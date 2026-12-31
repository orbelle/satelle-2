package web

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blob"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	sending   = 16
	toSend    = 32
	uploading = 4
	dropping  = 2
	dropEvery = 2 * time.Second
	longSend  = 10 * time.Minute

	nameMost = 255
	fieldMin = 64
	upload   = cloud.AttachmentsMost*cloud.AttachmentMost + 2*written
	anyFile  = "application/octet-stream"
)

var (
	errBusy   = cloud.Refuse(http.StatusServiceUnavailable, "The server is busy. Go back and send it again in a few seconds.")
	errBroken = cloud.Refuse(http.StatusBadRequest, "The form did not arrive whole, and nothing was sent. Go back and send it again.")
	errStore  = cloud.Refuse(http.StatusBadGateway, "The place that keeps the files does not answer, and nothing was sent. Go back and send it again, or send it without the files.")
	errForm   = cloud.Refuse(http.StatusForbidden, "This form did not come from a page of this server. Open the page again.")
)

type received struct {
	ledger.Attachment
	content *os.File
}

func (w *web) aside(ctx context.Context, do func() error) error {
	mine := ctx.Value(turnKey{}).(*place)
	mine.leave(false)
	err := do()
	if !mine.take(ctx) {
		return errBusy
	}
	return err
}

func tooLong(most int64) error {
	return cloud.Refuse(http.StatusRequestEntityTooLarge, "What was typed is larger than %d KiB, and more is not taken. Go back, and make it shorter.", most>>10)
}

func (w *web) withFiles(out http.ResponseWriter, r *http.Request, s *session) (done func(), err error) {
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); w.Contents == nil || kind != "multipart/form-data" {
		return w.form(out, r, s)
	}
	select {
	case w.uploads <- struct{}{}:
	default:
		return nil, errBusy
	}
	http.NewResponseController(out).SetReadDeadline(time.Now().Add(longSend))
	r.Body = http.MaxBytesReader(out, r.Body, upload)
	err = w.aside(r.Context(), func() error {
		err := s.receive(r)
		if err != nil {
			io.Copy(io.Discard, r.Body)
		}
		return err
	})
	done = func() {
		for _, f := range s.files {
			f.content.Close()
		}
		<-w.uploads
	}
	if err != nil {
		done()
		return nil, err
	}
	return done, nil
}

func (s *session) receive(r *http.Request) error {
	parts, err := r.MultipartReader()
	if err != nil {
		return errBroken
	}
	fields, left := url.Values{}, int64(written)
	for first := true; ; first = false {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) && !first {
			break
		}
		if err != nil {
			return errBroken
		}
		name := part.FormName()
		if name == pages.FilesField && !first {
			if err := s.keep(part); err != nil {
				return err
			}
			continue
		}
		value, err := io.ReadAll(io.LimitReader(part, left+1))
		if err != nil {
			return errBroken
		}
		if left -= int64(len(value) + len(name) + fieldMin); left < 0 {
			return tooLong(written)
		}
		if first && (name != "form" || !same(string(value), s.form())) {
			return errForm
		}
		fields.Add(name, string(value))
	}
	r.PostForm, r.Form = fields, fields
	return nil
}

func (s *session) keep(part *multipart.Part) error {
	_, said, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	name := s.named(said["filename"])
	f, err := os.CreateTemp("", "satelle-upload-")
	if err != nil {
		return err
	}
	kept := false
	defer func() {
		if !kept {
			f.Close()
		}
	}()
	if err := os.Remove(f.Name()); err != nil {
		return err
	}
	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(part, cloud.AttachmentMost+1))
	var full *os.PathError
	switch {
	case errors.As(err, &full):
		return err
	case err != nil:
		return errBroken
	case size == 0 && said["filename"] == "":
		return nil
	case len(s.files) == cloud.AttachmentsMost:
		return cloud.Refuse(http.StatusRequestEntityTooLarge, "At most %d files go together, and %q is one more. Nothing was sent. Go back and leave some out.", cloud.AttachmentsMost, name)
	case size > cloud.AttachmentMost:
		return cloud.Refuse(http.StatusRequestEntityTooLarge, "%q is larger than %d MiB, and nothing was sent. Go back and leave it out, or make it smaller.", name, cloud.AttachmentMost>>20)
	}
	start := make([]byte, 512)
	n, err := f.ReadAt(start, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	kind := sniffed(start[:n], part.Header.Get("Content-Type"))
	s.files, kept = append(s.files, received{ledger.Attachment{Name: name, Type: kind, Size: size, SHA256: hex.EncodeToString(sum.Sum(nil))}, f}), true
	return nil
}

func sniffed(start []byte, said string) string {
	if is := http.DetectContentType(start); pages.Picture(is) {
		return is
	}
	kind, _, err := mime.ParseMediaType(said)
	if err != nil || pages.Picture(kind) || (ledger.Attachment{Name: "a", Type: kind, SHA256: strings.Repeat("0", 64)}).Fault() != nil {
		return anyFile
	}
	return kind
}

func (s *session) named(said string) string {
	name := said[strings.LastIndexAny(said, `/\`)+1:]
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(name, "")))
	if name == "" || name == "." || name == ".." {
		name = "file"
	}
	end := path.Ext(name)
	if len(end) > 16 {
		end = ""
	}
	stem := strings.TrimSuffix(name, end)
	for n := 1; ; n++ {
		tail := end
		if n > 1 {
			tail = fmt.Sprintf(" (%d)%s", n, end)
		}
		short := stem[:min(len(stem), nameMost-len(tail))]
		for !utf8.ValidString(short) {
			short = short[:len(short)-1]
		}
		if name = short + tail; !slices.ContainsFunc(s.files, func(f received) bool { return f.Name == name }) {
			return name
		}
	}
}

func (o source) Files(ctx context.Context) (all []ledger.Attachment) {
	for _, f := range sessionOf(ctx).files {
		all = append(all, f.Attachment)
	}
	return all
}

func (o source) Keep(ctx context.Context, factory string) error {
	s := sessionOf(ctx)
	if len(s.files) == 0 {
		return nil
	}
	var err error
	if s.since, err = o.store.Now(ctx); err != nil {
		return err
	}
	return o.web.aside(ctx, func() error {
		sending, cancel := context.WithTimeout(ctx, longSend)
		defer cancel()
		for _, f := range s.files {
			if err := o.web.Contents.Put(sending, s.In(factory).Content(f.SHA256), f.Size, f.SHA256, io.NewSectionReader(f.content, 0, f.Size)); err != nil {
				o.web.Log.Printf("a file was not kept: %v", err)
				service.Fail(ctx, err)
				return errStore
			}
		}
		return nil
	})
}

func (o source) Detached(ctx context.Context, factory string) ([]cloud.Detached, error) {
	return o.store.Detached(ctx, sessionOf(ctx).ID, factory)
}

func (o source) Detach(ctx context.Context, factory string, a cloud.Act, act string, n int, sum string) error {
	c, err := o.store.Detach(ctx, sessionOf(ctx).as(factory), factory, a, act, n, sum)
	if err != nil {
		return err
	}
	return o.web.aside(ctx, func() error {
		o.web.drop(ctx, c)
		return nil
	})
}

func (w *web) drop(ctx context.Context, c store.Content) {
	select {
	case w.drops <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-w.drops }()
	if err := w.store.DropContent(ctx, c, w.Contents.Delete); err != nil {
		w.Log.Printf("content that was taken away is not deleted yet, and is tried again: %v", err)
		service.Fail(ctx, err)
	}
}

func (w *web) clears(ctx context.Context) {
	for {
		err := w.store.SendDetached(ctx)
		due, unread := w.store.DueContent(ctx)
		if err = errors.Join(err, unread); err != nil && ctx.Err() == nil {
			w.Log.Printf("what was taken away cannot be read, and is tried again: %v", err)
		}
		for _, c := range due {
			if ctx.Err() == nil {
				w.drop(ctx, c)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(dropEvery):
		}
	}
}

func (w *web) attachment(out http.ResponseWriter, r *http.Request) error {
	s, err := w.session(r)
	if errors.Is(err, cloud.ErrNotFound) || err == nil && w.Contents == nil {
		return errNoPage
	}
	if err != nil {
		return err
	}
	factory := r.PathValue("factory")
	ctx := context.WithValue(r.Context(), sessionKey{}, &s)
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return errNoPage
	}
	a, err := w.pages.Attachment(ctx, factory, r.PathValue("act"), n)
	if errors.Is(err, pages.ErrNotFound) {
		return errNoPage
	}
	if err != nil {
		return err
	}
	var content io.ReadCloser
	line := &place{turns: w.sends}
	defer line.leave(true)
	reading, cancel := context.WithTimeout(ctx, longSend)
	defer cancel()
	mine := ctx.Value(turnKey{}).(*place)
	mine.leave(false)
	if !line.take(ctx) {
		err = errBusy
	} else if content, _, err = w.Contents.Get(reading, s.In(factory).Content(a.SHA256)); err == nil {
		defer content.Close()
	}
	if err != nil {
		if !mine.take(ctx) || errors.Is(err, errBusy) {
			return errBusy
		}
		if errors.Is(err, blob.ErrNotFound) {
			return errNoPage
		}
		w.Log.Printf("a file cannot be shown: %v", err)
		service.Fail(ctx, err)
		return cloud.Refuse(http.StatusServiceUnavailable, "The place that keeps the files does not answer. Ask again in a few seconds.")
	}
	h := out.Header()
	kind, how := anyFile, "attachment"
	if pages.Picture(a.Type) {
		kind, how = a.Type, "inline"
	}
	h.Set("Content-Type", kind)
	h.Set("Content-Disposition", cmp.Or(mime.FormatMediaType(how, map[string]string{"filename": a.Name}), how))
	h.Set("Content-Length", strconv.FormatInt(a.Size, 10))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-store")
	w.strict(out)
	control := http.NewResponseController(out)
	control.SetWriteDeadline(time.Now().Add(longSend))
	defer control.SetWriteDeadline(time.Time{})
	io.Copy(out, content)
	return nil
}
