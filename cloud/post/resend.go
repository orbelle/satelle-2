package post

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	Origin = "https://api.resend.com"

	patience = 10 * time.Second
	largest  = 16 << 20
	page     = 100
	fresh    = 5 * time.Minute
	aboveAll = "email_above_quota"
)

var errSignature = errors.New("the webhook has no valid signature, or is older than five minutes")

type gone string

func (g gone) Error() string { return string(g) }

type moment struct{ time.Time }

func (m *moment) UnmarshalJSON(data []byte) (err error) {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999Z07"} {
		if m.Time, err = time.Parse(layout, text); err == nil {
			return nil
		}
	}
	return errors.New("the time of a mail cannot be read")
}

type headers map[string]string

func (h *headers) UnmarshalJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*h = headers{}
	for name, value := range raw {
		text, ok := value.(string)
		if all, several := value.([]any); several {
			ok = true
			for _, one := range all {
				text += fmt.Sprint(one) + " "
			}
		}
		if ok {
			(*h)[strings.ToLower(name)] = text
		}
	}
	return nil
}

type attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        *int64 `json:"size"`
}

type received struct {
	ID          string   `json:"id"`
	To          []string `json:"to"`
	Cc          []string `json:"cc"`
	Bcc         []string `json:"bcc"`
	ReceivedFor []string `json:"received_for"`
	CreatedAt   moment   `json:"created_at"`
	From        string   `json:"from"`
	Subject     string   `json:"subject"`
	MessageID   string   `json:"message_id"`

	Text           string       `json:"text"`
	HTML           string       `json:"html"`
	Headers        headers      `json:"headers"`
	Attachments    []attachment `json:"attachments"`
	Authentication struct {
		DMARC string `json:"dmarc"`
	} `json:"authentication"`
}

type resend struct {
	origin string
	key    string
	http   http.Client
}

func (r *resend) ask(ctx context.Context, path string, query url.Values, into any) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.origin+path+"?"+query.Encode(), nil)
	if err != nil {
		return errors.New("Resend cannot be asked for this mail")
	}
	req.Header.Set("Authorization", "Bearer "+r.key)
	req.Header.Set("User-Agent", "satelle-server")
	resp, err := r.http.Do(req)
	if err != nil {
		return errors.New("Resend cannot be reached")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, largest+1))
	switch {
	case err != nil:
		return errors.New("the answer of Resend ended too early")
	case len(body) > largest:
		return gone("it is too large to be fetched")
	case resp.StatusCode == http.StatusOK:
		if json.Unmarshal(body, into) != nil {
			return errors.New("the answer of Resend cannot be read")
		}
		return nil
	}
	var said struct {
		Name string `json:"name"`
	}
	json.Unmarshal(body, &said)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return gone("Resend no longer has its text")
	case resp.StatusCode == http.StatusForbidden && said.Name == aboveAll:
		return gone("Resend does not give out its text, because the account is above its quota")
	}
	return fmt.Errorf("Resend answers %d", resp.StatusCode)
}

func (r *resend) get(ctx context.Context, id string) (m received, err error) {
	err = r.ask(ctx, "/emails/receiving/"+url.PathEscape(id), url.Values{"html_format": {"cid"}}, &m)
	return m, err
}

func (r *resend) list(ctx context.Context, since time.Time) (all []received, err error) {
	query := url.Values{"limit": {strconv.Itoa(page)}, "start_date": {since.UTC().Format("2006-01-02T15:04:05.000Z")}}
	for {
		var one struct {
			HasMore bool       `json:"has_more"`
			Data    []received `json:"data"`
		}
		if err := r.ask(ctx, "/emails/receiving", query, &one); err != nil {
			return nil, err
		}
		all = append(all, one.Data...)
		if !one.HasMore || len(one.Data) == 0 {
			return all, nil
		}
		query.Set("after", one.Data[len(one.Data)-1].ID)
	}
}

func keyOf(secret string) ([]byte, error) {
	text, ok := strings.CutPrefix(secret, "whsec_")
	key, err := base64.StdEncoding.DecodeString(text)
	if !ok || err != nil || len(key) == 0 {
		return nil, errors.New("the signing secret of the webhook is none: one begins with whsec_")
	}
	return key, nil
}

func verify(key []byte, h http.Header, body []byte, now time.Time) error {
	id, stamp := h.Get("svix-id"), h.Get("svix-timestamp")
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if id == "" || err != nil || now.Sub(time.Unix(seconds, 0)).Abs() > fresh {
		return errSignature
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, signature := range strings.Fields(h.Get("svix-signature")) {
		text, ok := strings.CutPrefix(signature, "v1,")
		if got, err := base64.StdEncoding.DecodeString(text); ok && err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return errSignature
}
