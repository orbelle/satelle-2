package post

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAWebhookIsGoodOnlyWithItsSignatureAndForFiveMinutes(t *testing.T) {
	t.Parallel()
	key, err := keyOf("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	if err != nil {
		t.Fatal(err)
	}
	const body, good = `{"test": 2432232314}`, "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
	at := time.Unix(1614265330, 0)
	for name, c := range map[string]struct {
		id, stamp, signature, body string
		now                        time.Time
		good                       bool
	}{
		"as it was sent":            {signature: good, good: true},
		"among several signatures":  {signature: "v1,AAAA v2,x " + good, good: true},
		"almost five minutes later": {signature: good, now: at.Add(299 * time.Second), good: true},
		"later than five minutes":   {signature: good, now: at.Add(301 * time.Second)},
		"from the future":           {signature: good, now: at.Add(-301 * time.Second)},
		"with another body":         {signature: good, body: `{"test": 2432232315}`},
		"with another ID":           {signature: good, id: "msg_other"},
		"with a newer time":         {signature: good, stamp: "1614265331"},
		"with no time":              {signature: good, stamp: "now"},
		"of another version":        {signature: strings.Replace(good, "v1", "v2", 1)},
		"with no signature":         {},
	} {
		h := http.Header{}
		set := func(name, value, usual string) {
			if value == "" {
				value = usual
			}
			h.Set(name, value)
		}
		set("svix-id", c.id, "msg_p5jXN8AQM9LWM0D4loKWxJek")
		set("svix-timestamp", c.stamp, "1614265330")
		h.Set("svix-signature", c.signature)
		if c.body == "" {
			c.body = body
		}
		if c.now.IsZero() {
			c.now = at
		}
		if err := verify(key, h, []byte(c.body), c.now); (err == nil) != c.good {
			t.Errorf("a webhook %s: %v", name, err)
		}
	}
	for _, secret := range []string{"", "whsec_", "MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "whsec_?"} {
		if _, err := keyOf(secret); err == nil || secret != "" && strings.Contains(err.Error(), "MfKQ") {
			t.Errorf("the secret %q is taken: %v", secret, err)
		}
	}
}
