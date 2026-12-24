package posttest

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type Attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

type Mail struct {
	ID          string
	From        string
	To          []string
	ReceivedFor []string
	Subject     string
	Text        string
	HTML        string
	MessageID   string
	Headers     map[string]string
	DMARC       string
	Attachments []Attachment
	At          time.Time
}

type Resend struct {
	*httptest.Server
	Key    string
	Secret string
	Domain string
	Page   int

	secret  []byte
	mu      sync.Mutex
	away    bool
	mails   []Mail
	fetched []string
}

func random() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func New(t testing.TB) *Resend {
	t.Helper()
	secret := []byte(random())
	r := &Resend{Key: "re_" + random(), Secret: "whsec_" + base64.StdEncoding.EncodeToString(secret), Domain: "mail.example.com", Page: 100, secret: secret}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /emails/receiving", r.list)
	mux.HandleFunc("GET /emails/receiving/{id}", r.get)
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch {
		case req.Header.Get("Authorization") != "Bearer "+r.Key:
			http.Error(w, `{"name":"restricted_api_key"}`, http.StatusUnauthorized)
		case r.away:
			http.Error(w, `{"name":"internal_server_error"}`, http.StatusInternalServerError)
		default:
			mux.ServeHTTP(w, req)
		}
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *Resend) Receives(m Mail) Mail {
	r.mu.Lock()
	defer r.mu.Unlock()
	m.ID = cmp.Or(m.ID, random())
	m.MessageID = cmp.Or(m.MessageID, "<"+m.ID+"@sender.example>")
	if m.At.IsZero() {
		m.At = time.Now()
	}
	r.mails = append(r.mails, m)
	return m
}

func (r *Resend) Away(away bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.away = away
}

func (r *Resend) Fetched(id string) (times int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, one := range r.fetched {
		if one == id {
			times++
		}
	}
	return times
}

func (m Mail) fields() map[string]any {
	return map[string]any{"id": m.ID, "from": m.From, "to": slices.Concat([]string{}, m.To), "cc": []string{}, "bcc": []string{}, "created_at": m.At.UTC().Format("2006-01-02T15:04:05.000000Z"),
		"subject": m.Subject, "message_id": m.MessageID, "attachments": slices.Concat([]Attachment{}, m.Attachments)}
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (r *Resend) get(w http.ResponseWriter, req *http.Request) {
	id := req.PathValue("id")
	r.fetched = append(r.fetched, id)
	i := slices.IndexFunc(r.mails, func(m Mail) bool { return m.ID == id })
	if i < 0 {
		http.Error(w, `{"name":"not_found"}`, http.StatusNotFound)
		return
	}
	m := r.mails[i]
	all := m.fields()
	all["headers"], all["received_for"] = m.Headers, m.ReceivedFor
	for name, text := range map[string]string{"text": m.Text, "html": m.HTML} {
		if all[name] = nil; text != "" {
			all[name] = text
		}
	}
	if all["authentication"] = nil; m.DMARC != "" {
		all["authentication"] = map[string]string{"spf": "gray", "dkim": "gray", "dmarc": m.DMARC}
	}
	answer(w, all)
}

func (r *Resend) list(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	since, err := time.Parse(time.RFC3339Nano, q.Get("start_date"))
	size, bad := strconv.Atoi(q.Get("limit"))
	if err != nil || bad != nil {
		http.Error(w, `{"name":"validation_error"}`, http.StatusUnprocessableEntity)
		return
	}
	all := slices.DeleteFunc(slices.Clone(r.mails), func(m Mail) bool { return m.At.Before(since) })
	slices.SortStableFunc(all, func(a, b Mail) int { return b.At.Compare(a.At) })
	if after := q.Get("after"); after != "" {
		all = all[slices.IndexFunc(all, func(m Mail) bool { return m.ID == after })+1:]
	}
	size = min(size, r.Page)
	data := []map[string]any{}
	for _, m := range all[:min(size, len(all))] {
		data = append(data, m.fields())
	}
	answer(w, map[string]any{"object": "list", "has_more": len(all) > size, "data": data})
}

func (r *Resend) Webhook(m Mail) []byte {
	data := m.fields()
	data["email_id"], data["received_for"] = m.ID, slices.Concat([]string{}, m.ReceivedFor)
	delete(data, "id")
	body, _ := json.Marshal(map[string]any{"type": "email.received", "created_at": time.Now().UTC().Format(time.RFC3339Nano), "data": data})
	return body
}

func (r *Resend) Sign(body []byte, at time.Time) http.Header {
	id, stamp := "msg_"+random(), strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, r.secret)
	mac.Write([]byte(strings.Join([]string{id, stamp, string(body)}, ".")))
	h := http.Header{}
	h.Set("svix-id", id)
	h.Set("svix-timestamp", stamp)
	h.Set("svix-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	h.Set("Content-Type", "application/json")
	return h
}

func (r *Resend) Posts(t testing.TB, server string, body []byte, h http.Header) (status int) {
	t.Helper()
	at, err := url.JoinPath(server, "/hooks/resend")
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, at, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = h
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (r *Resend) Delivers(t testing.TB, server string, m Mail) (status int) {
	t.Helper()
	body := r.Webhook(m)
	return r.Posts(t, server, body, r.Sign(body, time.Now()))
}
