package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
)

const (
	ControlMember    = "self"
	MaxAttachment    = 1 << 20
	DefaultEvents    = 100
	MaxEvents        = 500
	EncodingText     = "text"
	EncodingBase64   = "base64"
	errNotFoundAsked = "no blob %s is cited by item %s in factory %q"
)

func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc, "minimum": 0}
}

var factoryArg = str("A factory this connection reaches (list_factories names them).")

func (c Call) state(name string) (Place, *factory.State, error) {
	place, err := c.Factory(name)
	if err != nil {
		return Place{}, nil, err
	}
	if place.State == nil {
		return Place{}, nil, fmt.Errorf("factory %q has no ledger loaded here", name)
	}
	return place, place.State, nil
}

func ListFactories() Tool {
	return Tool{
		Name:        "list_factories",
		Title:       "List factories",
		Description: "The factories this connection reaches and your account is bound in: slug, hub ID, applied policy and mode, your principal and roles, and story counts.",
		InputSchema: object(map[string]any{}),
		Run: func(_ context.Context, c Call) (any, error) {
			if err := c.Bind(&struct{}{}); err != nil {
				return nil, err
			}
			type row struct {
				Factory   string       `json:"factory"`
				HubID     string       `json:"hub_id"`
				Policy    string       `json:"policy"`
				Mode      string       `json:"mode"`
				Principal string       `json:"principal"`
				Roles     []string     `json:"roles"`
				Counts    frame.Counts `json:"counts"`
			}
			out := []row{}
			for _, name := range c.Grant.Factories {
				place, s, err := c.state(name)
				if err != nil {
					continue
				}
				f := frame.Build(s, frame.Settings{Now: time.Now()})
				out = append(out, row{Factory: place.Factory, HubID: s.HubID, Policy: f.Policy, Mode: f.Mode,
					Principal: place.Principal, Roles: append([]string{}, place.Roles...), Counts: f.Counts})
			}
			return map[string]any{"factories": out}, nil
		},
	}
}

type Member struct {
	Name     string `json:"name"`
	Origin   string `json:"origin"`
	Host     string `json:"host"`
	Workflow string `json:"default_workflow"`
	Control  bool   `json:"control"`
	Recorded bool   `json:"recorded"`
}

func OriginHost(origin string) string {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return ""
	}
	if strings.Contains(origin, "://") {
		u, err := url.Parse(origin)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Hostname())
	}
	rest := origin
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	host, _, ok := strings.Cut(rest, ":")
	if !ok || host == "" || strings.Contains(host, "/") {
		return ""
	}
	return strings.ToLower(host)
}

func ListMembers() Tool {
	return Tool{
		Name:        "list_members",
		Title:       "List members",
		Description: "A factory's members from its applied policy: name, origin, host, default workflow, and which is the control repository. An origin the applied policy does not record has recorded false.",
		InputSchema: object(map[string]any{"factory": factoryArg}, "factory"),
		Run: func(_ context.Context, c Call) (any, error) {
			var args struct {
				Factory string `json:"factory"`
			}
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			out := []Member{}
			if s.Policy != nil {
				names := make([]string, 0, len(s.Policy.Members))
				for name := range s.Policy.Members {
					names = append(names, name)
				}
				slices.Sort(names)
				for _, name := range names {
					origin, recorded := s.Policy.Origins[name]
					origin = factory.StripUserinfo(origin)
					recorded = recorded && origin != ""
					out = append(out, Member{Name: name, Origin: origin, Host: OriginHost(origin), Workflow: s.Policy.Members[name],
						Control: name == ControlMember, Recorded: recorded})
				}
			}
			return map[string]any{"factory": place.Factory, "applied": s.Policy != nil, "members": out}, nil
		},
	}
}

type ItemsArgs struct {
	Factory  string   `json:"factory"`
	State    string   `json:"state"`
	Station  string   `json:"station"`
	Member   string   `json:"member"`
	Kind     string   `json:"kind"`
	Tags     []string `json:"tag"`
	Category string   `json:"category"`
	RaisedBy string   `json:"raised_by"`
	Mine     bool     `json:"mine"`
	Q        string   `json:"q"`
	ID       string   `json:"id"`
	Sort     string   `json:"sort"`
	Cursor   string   `json:"cursor"`
	Limit    int      `json:"limit"`
}

func (a ItemsArgs) values() url.Values {
	v := url.Values{}
	for k, val := range map[string]string{"state": a.State, "station": a.Station, "member": a.Member, "kind": a.Kind,
		"category": a.Category, "raised_by": a.RaisedBy, "q": a.Q, "id": a.ID, "sort": a.Sort, "cursor": a.Cursor} {
		if val != "" {
			v.Set(k, val)
		}
	}
	for _, t := range a.Tags {
		v.Add("tag", t)
	}
	if a.Mine {
		v.Set("mine", "1")
	}
	if a.Limit != 0 {
		v.Set("limit", strconv.Itoa(a.Limit))
	}
	return v
}

func ListItems() Tool {
	return Tool{
		Name:  "list_items",
		Title: "List stories",
		Description: fmt.Sprintf("A factory's stories as the web list shows them (frame.List rows), with its filters, sort, cursor and limit (default %d, at most %d). Pass next_cursor back as cursor for the next page.",
			frame.DefaultLimit, frame.MaxLimit),
		InputSchema: object(map[string]any{
			"factory":   factoryArg,
			"state":     map[string]any{"type": "string", "enum": frame.States, "description": "Only stories in this state."},
			"station":   str("Only stories at this station."),
			"member":    str("Only stories for this member."),
			"kind":      str("Only items of this kind."),
			"tag":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Only stories carrying every tag given."},
			"category":  str("Only stories of this category."),
			"raised_by": str("Only stories this principal raised."),
			"mine":      map[string]any{"type": "boolean", "description": "Only stories you raised."},
			"q":         str("Words in the title."),
			"id":        str("An item ID or its prefix."),
			"sort":      map[string]any{"type": "string", "enum": frame.Sorts},
			"cursor":    str("next_cursor from the previous page."),
			"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": frame.MaxLimit},
		}, "factory"),
		Run: func(_ context.Context, c Call) (any, error) {
			var args ItemsArgs
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			if args.Limit > frame.MaxLimit || args.Limit < 0 {
				return nil, fmt.Errorf("limit %d refused: %w", args.Limit, frame.ErrLimit)
			}
			q, err := frame.ParseQuery(args.values(), place.Principal)
			if err != nil {
				return nil, err
			}
			now := time.Now()
			x := place.Index
			if x == nil {
				x = &frame.Index{}
			}
			x.Sync(s, now)
			page, err := x.List(q, now)
			if err != nil {
				return nil, err
			}
			return map[string]any{"factory": place.Factory, "seq": page.Seq, "sort": page.Sort, "limit": page.Limit,
				"total": page.Total, "counts": page.Counts, "rows": page.Rows, "next_cursor": page.Next}, nil
		},
	}
}

type Attachment struct {
	frame.Citation
	Seq     uint64 `json:"seq"`
	Op      string `json:"op"`
	Station string `json:"station,omitempty"`
}

func attachments(events []factory.Event) []Attachment {
	out := []Attachment{}
	seen := map[string]bool{}
	for _, e := range events {
		for _, c := range frame.Cited(e) {
			if seen[c.Digest] {
				continue
			}
			seen[c.Digest] = true
			out = append(out, Attachment{Citation: c, Seq: e.Sequence, Op: e.Operation, Station: e.Station})
		}
	}
	return out
}

func page(events []factory.Event, after uint64, limit int) ([]hub.Event, uint64) {
	out := []hub.Event{}
	for _, e := range events {
		if e.Sequence <= after {
			continue
		}
		if len(out) == limit {
			return out, out[len(out)-1].Seq
		}
		out = append(out, hub.Event{Envelope: e.Envelope(), Hash: e.Hash})
	}
	return out, 0
}

func eventLimit(n int) (int, error) {
	switch {
	case n == 0:
		return DefaultEvents, nil
	case n < 0 || n > MaxEvents:
		return 0, fmt.Errorf("limit %d refused: limit must be 1 to %d", n, MaxEvents)
	}
	return n, nil
}

func noItem(factoryName, id string) error {
	return fmt.Errorf("no item %q in factory %q's ledger", id, factoryName)
}

func GetItem() Tool {
	return Tool{
		Name:  "get_item",
		Title: "Get an item",
		Description: fmt.Sprintf("One item (frame.Item: state, station, route, criteria, gates, presentations, requests, evidence), its ledger events paged by sequence (after, limit default %d, at most %d; next_after when more), and the blobs its events cite, which get_attachment returns.",
			DefaultEvents, MaxEvents),
		InputSchema: object(map[string]any{
			"factory": factoryArg,
			"item_id": str("The item's ID, for example sto_1a2b3c4d."),
			"after":   num("Return events after this sequence (default 0)."),
			"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": MaxEvents},
		}, "factory", "item_id"),
		Run: func(_ context.Context, c Call) (any, error) {
			var args struct {
				Factory string `json:"factory"`
				ItemID  string `json:"item_id"`
				After   uint64 `json:"after"`
				Limit   int    `json:"limit"`
			}
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			limit, err := eventLimit(args.Limit)
			if err != nil {
				return nil, err
			}
			it, err := frame.ItemOf(s, args.ItemID, time.Now(), place.Blob)
			if errors.Is(err, frame.ErrNoItem) {
				return nil, noItem(place.Factory, args.ItemID)
			}
			if err != nil {
				return nil, err
			}
			all := s.ItemEvents(args.ItemID)
			events, next := page(all, args.After, limit)
			out := map[string]any{"factory": place.Factory, "item": it, "events": events, "attachments": attachments(all)}
			if next != 0 {
				out["next_after"] = next
			}
			return out, nil
		},
	}
}

func digestOf(raw string) (string, bool) {
	sum := "sha256:" + strings.TrimPrefix(strings.TrimSpace(raw), "sha256:")
	return sum, factory.ValidBlobDigest(sum)
}

func GetAttachment() Tool {
	return Tool{
		Name:  "get_attachment",
		Title: "Get an attachment",
		Description: "The body of a blob the item's own events cite (gate output, judge prompt, context and verdict, train evidence, policy tree, imported history), by sha256. " +
			"Text is returned as text and anything else as base64, up to 1 MiB; a larger body is refused naming its size.",
		InputSchema: object(map[string]any{
			"factory": factoryArg,
			"item_id": str("The item whose events cite the blob."),
			"sha256":  str("The blob's digest, sha256:<64 hex> or the hex alone, as get_item lists it."),
		}, "factory", "item_id", "sha256"),
		Run: func(_ context.Context, c Call) (any, error) {
			var args struct {
				Factory string `json:"factory"`
				ItemID  string `json:"item_id"`
				SHA256  string `json:"sha256"`
			}
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			if s.Items[args.ItemID] == nil {
				return nil, noItem(place.Factory, args.ItemID)
			}
			sum, ok := digestOf(args.SHA256)
			if !ok {
				return nil, fmt.Errorf("sha256 %q is not a blob digest (sha256:<64 lower-case hex>)", args.SHA256)
			}
			cited := slices.ContainsFunc(attachments(s.ItemEvents(args.ItemID)), func(a Attachment) bool { return a.Digest == sum })
			if !cited || place.Blob == nil {
				return nil, fmt.Errorf(errNotFoundAsked, sum, args.ItemID, place.Factory)
			}
			data, err := place.Blob(sum)
			if errors.Is(err, blobstore.ErrNotFound) {
				return nil, fmt.Errorf("blob %s is cited by item %s but not held by factory %q", sum, args.ItemID, place.Factory)
			}
			if err != nil {
				return nil, err
			}
			if len(data) > MaxAttachment {
				return nil, fmt.Errorf("blob %s is %d bytes, over the %d byte limit; open it from the item's page instead", sum, len(data), MaxAttachment)
			}
			out := map[string]any{"factory": place.Factory, "item_id": args.ItemID, "sha256": sum, "size": len(data)}
			if utf8.Valid(data) {
				out["encoding"], out["body"] = EncodingText, string(data)
			} else {
				out["encoding"], out["body"] = EncodingBase64, base64.StdEncoding.EncodeToString(data)
			}
			return out, nil
		},
	}
}

func GetLedger() Tool {
	return Tool{
		Name:  "get_ledger",
		Title: "Read the ledger",
		Description: fmt.Sprintf("A factory's hash-chained ledger: events after a sequence (limit default %d, at most %d), each with its previous hash (prev) and hash, and the head; next_after when more.",
			DefaultEvents, MaxEvents),
		InputSchema: object(map[string]any{
			"factory": factoryArg,
			"after":   num("Return events after this sequence (default 0)."),
			"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": MaxEvents},
		}, "factory"),
		Run: func(_ context.Context, c Call) (any, error) {
			var args struct {
				Factory string `json:"factory"`
				After   uint64 `json:"after"`
				Limit   int    `json:"limit"`
			}
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			limit, err := eventLimit(args.Limit)
			if err != nil {
				return nil, err
			}
			seq, head := s.Head()
			if args.After > seq {
				return nil, fmt.Errorf("no events after %d: factory %q's head is at %d", args.After, place.Factory, seq)
			}
			from := min(args.After, uint64(len(s.Events)))
			events, next := page(s.Events[from:], args.After, limit)
			out := map[string]any{"factory": place.Factory, "hub_id": s.HubID, "head": map[string]any{"seq": seq, "hash": head}, "events": events}
			if next != 0 {
				out["next_after"] = next
			}
			return out, nil
		},
	}
}

func Status() Tool {
	return Tool{
		Name:        "status",
		Title:       "Factory status",
		Description: "A factory's activity frame, as satelle tui --json prints it: stories in progress, held, waiting approvals and queued, with counts and the ledger head.",
		InputSchema: object(map[string]any{"factory": factoryArg}, "factory"),
		Run: func(_ context.Context, c Call) (any, error) {
			var args struct {
				Factory string `json:"factory"`
			}
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			_, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			return frame.Build(s, frame.Settings{Now: time.Now()}), nil
		},
	}
}

func ListRequests() Tool {
	return Tool{
		Name:        "list_requests",
		Title:       "List requests",
		Description: "A factory's requests forwarded to a person (the Andon cord), oldest first, with each one's screening. Answering is not offered here.",
		InputSchema: object(map[string]any{"factory": factoryArg}, "factory"),
		Run: func(_ context.Context, c Call) (any, error) {
			var args struct {
				Factory string `json:"factory"`
			}
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			f := frame.Build(s, frame.Settings{Now: time.Now()})
			return map[string]any{"factory": place.Factory, "requests": f.Approvals}, nil
		},
	}
}
