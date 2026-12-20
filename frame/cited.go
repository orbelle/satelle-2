package frame

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
)

const (
	OpPolicyApply   = "policy.apply"
	OpStoryImport   = factory.OpStoryImport
	OpAttachmentAdd = "attachment.added"
)

type Citation struct {
	Digest string `json:"digest"`
	Field  string `json:"field"`
	Gate   string `json:"gate,omitempty"`
}

type citations struct {
	out  []Citation
	seen map[string]bool
}

func (c *citations) add(sum, field, gate string) {
	if !factory.ValidBlobDigest(sum) || c.seen[sum] {
		return
	}
	c.seen[sum] = true
	c.out = append(c.out, Citation{Digest: sum, Field: field, Gate: gate})
}

func (c *citations) result(prefix string, r factory.CheckResult) {
	c.add(r.Output, prefix+"output", r.Gate)
	for _, a := range r.Reviews {
		c.add(a.Prompt, prefix+"reviews.prompt", r.Gate)
		c.add(a.Context, prefix+"reviews.context", r.Gate)
		c.add(a.Output, prefix+"reviews.output", r.Gate)
	}
}

func Cited(e factory.Event) []Citation {
	c := &citations{seen: map[string]bool{}}
	raw := []byte(e.Evidence)
	switch e.Operation {
	case factory.OpGateResult:
		var r factory.CheckResult
		if json.Unmarshal(raw, &r) == nil {
			c.result("", r)
		}
	case factory.OpTrainStep:
		var t factory.TrainStep
		if json.Unmarshal(raw, &t) == nil {
			c.add(t.Evidence, "evidence", "")
			c.add(t.Output, "output", "")
			for _, r := range t.Results {
				c.result("results.", r)
			}
		}
	case factory.OpSessionLogStored:
		var l factory.SessionLog
		if json.Unmarshal(raw, &l) == nil {
			c.add(l.Log, "log", "")
		}
	case factory.OpRecordAttached:
		if r, ok := factory.RecordOf(e); ok {
			c.add(r.SHA256, "record", "")
		}
	case OpPolicyApply:
		var p struct {
			Tree string `json:"tree"`
		}
		if json.Unmarshal(raw, &p) == nil {
			c.add(p.Tree, "tree", "")
		}
	case OpStoryImport:
		var p struct {
			History     string            `json:"history"`
			Attachments []json.RawMessage `json:"attachments"`
		}
		if json.Unmarshal(raw, &p) == nil {
			c.add(p.History, "history", "")
			for _, a := range p.Attachments {
				c.add(attachmentDigest(a), "attachments", "")
			}
		}
	}
	return c.out
}

func attachmentDigest(raw json.RawMessage) string {
	var sum string
	if json.Unmarshal(raw, &sum) == nil {
		return sum
	}
	var named struct {
		SHA256 string `json:"sha256"`
	}
	if json.Unmarshal(raw, &named) == nil {
		return named.SHA256
	}
	return ""
}

func CitedBy(events []factory.Event) map[string]bool {
	out := map[string]bool{}
	for _, e := range events {
		for _, c := range Cited(e) {
			out[c.Digest] = true
		}
	}
	return out
}
