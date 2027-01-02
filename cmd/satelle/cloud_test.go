package main

import (
	"cmp"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type cloudStandIn struct {
	*httptest.Server
	mu     sync.Mutex
	keys   map[string]ed25519.PublicKey
	hosts  map[string]*cloud.Host
	prime  int64
	events map[string][]ledger.Event
	old    bool
	rights []string
	work   bool
	only   string
	gives  cloud.GitToken
	shut   bool

	questions int
	orders    []cloud.Order

	commands []cloud.Command
	carries  func(c cloud.Command) cloud.Answer
	back     []string
	leads    map[string]*ledStandIn

	contents map[string]string
	items    map[string]cloud.FoundItem
	asked    []string

	services *cloud.Services

	gitHub      func(cloud.AskGitHub) (cloud.GitHubTold, error)
	askedGitHub []cloud.AskGitHub

	answers http.Handler
	named   string
	reached map[string]int
}

type ledStandIn struct {
	commands bool
	handed   []cloud.Command
	answers  map[string]cloud.Answer
}

func newCloud(t *testing.T) *cloudStandIn {
	t.Helper()
	s := &cloudStandIn{keys: map[string]ed25519.PublicKey{}, hosts: map[string]*cloud.Host{}, events: map[string][]ledger.Event{}, rights: staff.Rights(), contents: map[string]string{}, items: map[string]cloud.FoundItem{}, reached: map[string]int{}, leads: map[string]*ledStandIn{}}
	mux := http.NewServeMux()
	handle := func(pattern string, answer func(r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			said, err := answer(r)
			if fault, is := err.(cloud.Fault); is {
				w.WriteHeader(fault.Status)
				said = fault
			} else if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				said = cloud.Fault{Text: err.Error()}
			}
			json.NewEncoder(w).Encode(said)
		})
	}
	of := func(pattern string, answer func(r *http.Request, this *cloud.Host, factory string) (any, error)) {
		handle(pattern, func(r *http.Request) (any, error) {
			this := s.hosts[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
			if this == nil {
				return nil, cloud.Refuse(http.StatusUnauthorized, "the sign-in is not known")
			}
			factory := r.URL.Query().Get("factory")
			if factory != "" && s.events[factory] == nil {
				return nil, cloud.Refuse(http.StatusNotFound, "there is no factory %s", factory)
			}
			return answer(r, this, factory)
		})
	}
	handle("POST "+cloud.DevicePath, func(r *http.Request) (any, error) {
		var asked cloud.Asked
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil {
			return nil, err
		}
		signed := cloud.ByPerson
		if asked.Device {
			signed = cloud.ByDevice
		}
		return cloud.Device{Code: s.signs(asked.Machine, signed), Word: "BCDF-GHJK", Address: s.URL + "/device"}, nil
	})
	handle("POST "+cloud.TokenPath, func(r *http.Request) (any, error) {
		var redeem cloud.Redeem
		err := json.NewDecoder(r.Body).Decode(&redeem)
		return cloud.Credential{Token: redeem.Code, Principal: "ann", Hub: s.URL}, err
	})
	handle("POST "+cloud.ChallengePath, func(*http.Request) (any, error) { return cloud.Challenge{Value: "a-challenge"}, nil })
	handle("POST "+cloud.KeyTokenPath, func(r *http.Request) (any, error) {
		var signed cloud.Signed
		var said cloud.Statement
		if err := json.NewDecoder(r.Body).Decode(&signed); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(signed.Statement), &said); err != nil {
			return nil, err
		}
		for name, public := range s.keys {
			if cloud.Fingerprint(public) == said.Key && said.Value == "a-challenge" && ed25519.Verify(public, signed.Message(), signed.Signature) {
				return cloud.Credential{Token: s.signs(said.Host, cloud.ByKey), Principal: "ann", Hub: s.URL, Key: name, Work: s.work, Factory: s.only}, nil
			}
		}
		return nil, cloud.Refuse(http.StatusForbidden, "the sign-in was refused")
	})
	of("POST "+cloud.FactoriesPath, func(r *http.Request, this *cloud.Host, _ string) (any, error) {
		var join cloud.Join
		if err := json.NewDecoder(r.Body).Decode(&join); err != nil {
			return nil, err
		}
		if s.shut {
			return nil, cloud.Refuse(http.StatusForbidden, "the factory is shut")
		}
		if join.Does != "" && staff.Fits(join.Does, s.rights) != join.Does {
			return nil, cloud.Refuse(http.StatusForbidden, "%s needs the right %s", join.Does, staff.Needs(join.Does))
		}
		if join.Does = cmp.Or(join.Does, this.Does, staff.Lead); !s.old {
			this.Does, this.Manages, this.Seen = join.Does, slices.Contains(s.rights, staff.Manage), time.Now().UTC()
		}
		if s.events[join.Name] == nil {
			s.events[join.Name] = []ledger.Event{join.First}
		}
		return s.head(join.Name), nil
	})
	of("POST "+cloud.GitTokenPath, func(*http.Request, *cloud.Host, string) (any, error) {
		if s.gives.Token == "" {
			return nil, cloud.Refuse(http.StatusNotFound, "there is no git token")
		}
		return s.gives, nil
	})
	of("POST "+cloud.GitHubPath, func(r *http.Request, _ *cloud.Host, _ string) (any, error) {
		var ask cloud.AskGitHub
		if err := json.NewDecoder(r.Body).Decode(&ask); err != nil {
			return nil, err
		}
		s.askedGitHub = append(s.askedGitHub, ask)
		return s.gitHub(ask)
	})
	of("GET "+cloud.HeadPath, func(_ *http.Request, _ *cloud.Host, factory string) (any, error) { return s.head(factory), nil })
	of("GET "+cloud.EventsPath, func(r *http.Request, _ *cloud.Host, factory string) (any, error) {
		after, err := strconv.Atoi(r.URL.Query().Get("after"))
		return s.events[factory][min(max(after, 0), len(s.events[factory])):], err
	})
	of("POST "+cloud.EventsPath, func(r *http.Request, _ *cloud.Host, factory string) (any, error) {
		var more []ledger.Event
		if err := json.NewDecoder(r.Body).Decode(&more); err != nil {
			return nil, err
		}
		head := s.head(factory)
		if err := ledger.Continue(head.Sequence, head.Hash, more); err != nil {
			return nil, err
		}
		s.events[factory] = append(s.events[factory], more...)
		return s.head(factory), nil
	})
	of("GET "+cloud.HostsPath, func(_ *http.Request, this *cloud.Host, _ string) (any, error) { return s.seenBy(this), nil })
	of("POST "+cloud.HandBackPath, func(_ *http.Request, this *cloud.Host, _ string) (any, error) {
		this.HandedBack = true
		return s.seenBy(this), nil
	})
	of("POST "+cloud.PrimePath, func(r *http.Request, this *cloud.Host, factory string) (any, error) {
		var beat cloud.Beat
		if err := json.NewDecoder(r.Body).Decode(&beat); err != nil {
			return nil, err
		}
		if s.prime == 0 && !beat.Leaves && this.Leads() {
			s.prime = this.ID
		}
		this.Seen, this.Serves, this.Version, this.Agents, this.Offer, this.Aside = time.Now().UTC(), !beat.Leaves, beat.Version, beat.Agents, beat.Offer, beat.Aside
		n := cloud.Naming{Term: 1, Prime: s.prime == this.ID, Milliseconds: cloud.LeaseLife.Milliseconds(), Head: s.head(factory), Hosts: s.seenBy(this)}
		if n.Prime && beat.Term == n.Term {
			n.Commands = s.led(factory).hands(beat)
		}
		return n, nil
	})
	commanded := func(id string) (any, error) {
		for _, c := range s.commands {
			if c.ID == id && s.carries != nil {
				a := s.carries(c)
				a.ID, a.Handed = id, true
				return a, nil
			}
		}
		return cloud.Answer{ID: id}, nil
	}
	of("POST "+cloud.CommandsPath, func(r *http.Request, this *cloud.Host, _ string) (any, error) {
		var c cloud.Command
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			return nil, err
		}
		c.Host, c.Account = this.ID, this.Principal
		s.commands = append(s.commands, c)
		return commanded(c.ID)
	})
	of("POST "+cloud.OrdersPath, func(r *http.Request, _ *cloud.Host, _ string) (any, error) {
		var o cloud.Order
		err := json.NewDecoder(r.Body).Decode(&o)
		s.orders = append(s.orders, o)
		return cloud.Answer{ID: o.ID, Story: "12"}, err
	})
	of("POST "+cloud.QueryPath, func(r *http.Request, this *cloud.Host, factory string) (any, error) {
		s.questions++
		return s.answersQuestion(r.Body, this, factory)
	})
	of("GET "+cloud.CommandsPath, func(r *http.Request, _ *cloud.Host, _ string) (any, error) {
		return commanded(r.URL.Query().Get("id"))
	})
	of("DELETE "+cloud.CommandsPath, func(r *http.Request, _ *cloud.Host, _ string) (any, error) {
		s.back = append(s.back, r.URL.Query().Get("id"))
		return commanded(r.URL.Query().Get("id"))
	})
	of("GET "+cloud.ItemsPath+"{item}", func(r *http.Request, _ *cloud.Host, _ string) (any, error) {
		id := r.PathValue("item")
		s.asked = append(s.asked, id)
		return s.items[id], nil
	})
	of("GET "+cloud.ServicesPath, func(*http.Request, *cloud.Host, string) (any, error) {
		if s.services == nil {
			return nil, cloud.Refuse(http.StatusNotFound, "the hub has nothing here")
		}
		return s.services, nil
	})
	mux.HandleFunc("GET "+cloud.AttachmentsPath+"{sum}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		content, held := s.contents[r.PathValue("sum")]
		if s.hosts[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] == nil || r.URL.Query().Get("factory") != "trial" || !held {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(cloud.Fault{Text: "there is no such content"})
			return
		}
		w.Write([]byte(content))
	})
	handle("GET "+cloud.AddressPath, func(*http.Request) (any, error) { return cloud.Address{Hub: cmp.Or(s.named, s.URL)}, nil })
	s.answers = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			s.mu.Lock()
			s.reached["http://"+r.Host]++
			s.mu.Unlock()
		}
		mux.ServeHTTP(w, r)
	})
	s.Server = httptest.NewServer(s.answers)
	t.Cleanup(s.Close)
	return s
}

func (s *cloudStandIn) led(factory string) *ledStandIn {
	if s.leads[factory] == nil {
		s.leads[factory] = &ledStandIn{answers: map[string]cloud.Answer{}}
	}
	return s.leads[factory]
}

func (l *ledStandIn) hands(beat cloud.Beat) (open []cloud.Command) {
	l.commands = beat.Commands
	for _, a := range beat.Answers {
		l.answers[a.ID] = a
	}
	for _, c := range l.handed {
		if _, answered := l.answers[c.ID]; !answered && l.commands {
			open = append(open, c)
		}
	}
	return open
}

func (s *cloudStandIn) answersQuestion(question io.Reader, this *cloud.Host, factory string) (any, error) {
	data, err := io.ReadAll(question)
	if err != nil {
		return nil, err
	}
	q, err := query.ReadAsked(data)
	if err != nil {
		return nil, err
	}
	events, now := s.events[factory], time.Now()
	applied, state, err := engine.Fold(events)
	if err != nil {
		return nil, err
	}
	of := func(part string, named []any) (rows []query.Values, err error) {
		switch part {
		case "applied":
			return []query.Values{query.InForce(applied, state)}, nil
		case "status":
			o := query.StatusOf{At: now, Due: engine.Decide(applied, state, now), Crew: query.Crew{Applied: applied, State: state, Hosts: s.seenBy(this)}}
			return []query.Values{o.Says(query.Asides{}, func(engine.Action) (time.Duration, bool) { return 0, false })}, nil
		}
		for _, one := range named {
			switch id, _ := one.(string); {
			case part == "record":
				if n := one.(int64); n > 0 && n <= int64(len(events)) {
					rows = append(rows, query.Values{"id": n, "hash": events[n-1].Hash, "prev": events[n-1].Prev, "event": events[n-1]})
				}
			case part == query.Versions && applied.Sets[id] != nil:
				rows = append(rows, query.Values{"id": id, "commit": query.CommitOf(applied.Sets[id]), "set": applied.Sets[id]})
			case part == "item" && state.Items[id] != nil:
				text, err := engine.WriteItem(*state.Items[id])
				if err != nil {
					return nil, err
				}
				rows = append(rows, query.Values{"id": id, "state": json.RawMessage(text)})
			}
		}
		return rows, nil
	}
	head := s.head(factory)
	f := &query.Facts{Event: head.Sequence, Hash: head.Hash, At: now, Applied: applied, State: state, Hosts: s.seenBy(this), Reads: func(string) error { return nil }, Of: of,
		Events: func(span ledger.Span, each func(ledger.Event) bool) error {
			for _, e := range events {
				if e.Sequence >= span.From && e.Sequence <= span.To && !each(e) {
					break
				}
			}
			return nil
		}}
	r, err := query.Begin(factory, q.After, head.Sequence, head.Hash, func(uint64) (string, error) { return "", nil })
	if err == nil {
		_, err = r.Answers(q, f, q.Room())
	}
	if err != nil {
		return nil, err
	}
	return r.Says(""), nil
}

func (s *cloudStandIn) names(address string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.named = address
	clear(s.reached)
}

func (s *cloudStandIn) reachedOnly(t *testing.T, address string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reached) != 1 || s.reached[address] == 0 {
		t.Errorf("the machine reached %v, and not only %s", s.reached, address)
	}
}

func (s *cloudStandIn) signs(machine, how string) (token string) {
	token = "token-" + rand.Text()
	s.hosts[token] = &cloud.Host{ID: int64(len(s.hosts) + 1), Machine: machine, Signed: how, Principal: "ann"}
	return token
}

func (s *cloudStandIn) head(factory string) cloud.Head {
	sequence, hash := ledger.Head(s.events[factory])
	return cloud.Head{Sequence: sequence, Hash: hash}
}

func (s *cloudStandIn) seenBy(this *cloud.Host) (all []cloud.Host) {
	for _, h := range slices.SortedFunc(maps.Values(s.hosts), func(a, b *cloud.Host) int { return int(a.ID - b.ID) }) {
		if h.Seen.IsZero() {
			continue
		}
		known := *h
		known.This, known.Prime = h == this, h.ID == s.prime
		all = append(all, known)
	}
	return all
}

func (s *cloudStandIn) newKey(t *testing.T, name string) (private string) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[name] = public
	return base64.StdEncoding.EncodeToString(key.Seed())
}

func (w *world) tells(out string, wants ...string) {
	w.t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			w.t.Errorf("it does not say %q:\n%s", want, out)
		}
	}
}

func (w *world) given() string { return w.read(".config/satelle/factories/list.json") }

func readyToJoin(t *testing.T) (w *world, server string) {
	t.Helper()
	w, server = newWorld(t), newCloud(t).URL
	w.ok("login", server)
	return w, server
}

func TestJoinLeavesASoundServiceAsItIs(t *testing.T) {
	t.Parallel()
	w, _ := readyToJoin(t)
	w.setting("linger")
	w.program = filepath.Join(t.TempDir(), "satelle")
	w.must(os.Link(program, w.program))
	w.ok("service", "install", "--give-way", "off")
	w.ok("service", "drop")
	unit, calls := w.read(".config/systemd/user/satelle.service"), w.changing()
	sound := func(more ...string) {
		t.Helper()
		w.tells(w.ok("join", "--as", "lead"), append(more, w.factory+" is given to the service", "the service runs, starts at boot, and works for this factory")...)
		if unit == "" || w.read(".config/systemd/user/satelle.service") != unit || !slices.Equal(w.changing(), calls) || !strings.Contains(w.given(), w.factory) {
			t.Errorf("join changed the service, or did not give the factory: %v\n%s", w.changing(), w.given())
		}
	}
	sound()
	w.ok("service", "drop")
	theirs := w.program
	w.program = program
	sound("it runs " + theirs + ", satelle dev")
}

func TestJoinWithoutTheServiceOnlyJoins(t *testing.T) {
	t.Parallel()
	w, server := readyToJoin(t)
	for _, args := range [][]string{{"join", "--as", "lead", "--no-service"}, {"join", server, "--as", "lead", "--no-service"}} {
		w.tells(w.ok(args...), "joined to "+server, "satelle service install")
		if _, err := os.Stat(w.unit()); err == nil || len(w.changing()) != 0 || w.given() != "" {
			t.Errorf("%v set up a service: %v\n%s", args, w.changing(), w.given())
		}
	}
	w.refused("satelle COMMAND", "join", server, "another")
}

func TestACommandWithoutServeWorksAtTheAddressThatTheServerNames(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	hub := httptest.NewServer(server.answers)
	t.Cleanup(hub.Close)
	kept := func() (s client.SignIn) {
		t.Helper()
		w.must(json.Unmarshal([]byte(w.read(filepath.Join(".config/satelle/sign-ins", url.PathEscape(server.URL)+".json"))), &s))
		return s
	}
	join := []string{"join", "--as", "lead", "--no-service"}
	w.ok("login", server.URL)
	w.ok(join...)
	was := kept()

	server.names(hub.URL)
	w.tells(w.ok(join...), "joined to "+server.URL)
	server.reachedOnly(t, hub.URL)
	want := was
	want.Hub = hub.URL
	if now := kept(); now != want {
		t.Errorf("after the move the sign-in names %q, and not %q, or is another one", now.Hub, want.Hub)
	}

	server.names("")
	w.ok("status")
	server.reachedOnly(t, server.URL)

	server.names("http://hub.example")
	w.tells(w.ok(join...), "joined to "+server.URL, "satelle: the address that "+server.URL+" gives is not kept", "it must be https")
	server.reachedOnly(t, server.URL)
	if now := kept(); now != was {
		t.Errorf("after an address that is not safe the sign-in names %q, and not %q, or is another one", now.Hub, was.Hub)
	}
}

func TestJoinSucceedsWhereNoServiceCanBeInstalled(t *testing.T) {
	t.Parallel()
	w, server := readyToJoin(t)
	w.setting("broken")
	out := w.ok("join", "--as", "lead")
	w.tells(out, "joined to "+server, "Failed to connect to bus", "satelle serve does the work")
	if _, err := os.Stat(w.unit()); err == nil || strings.Contains(out, "wrote") {
		t.Errorf("a unit is left, or join says so:\n%s", out)
	}
}

func TestLoginWithAKeySignsInAndSaysNoKey(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	private := server.newKey(t, "setup")
	vault := filepath.Join(t.TempDir(), "vault")
	w.write(vault, private+"\n")
	plain := w.env
	for how, c := range map[string]struct{ env, args []string }{
		"the variable": {[]string{"SATELLE_AGENT_SIGNIN_KEY=" + private}, []string{"--key"}},
		"a command":    {[]string{"VAULT=" + vault}, []string{"--key-from", `cat "$VAULT"`}},
	} {
		w.env = append(slices.Clone(plain), c.env...)
		out := w.ok(append([]string{"login", server.URL}, c.args...)...)
		if out != "signed in to "+server.URL+" as ann with the key setup" {
			t.Errorf("login with the key of %s says\n%s", how, out)
		}
		w.env = plain
		out = w.ok("join", "--as", "lead", "--no-service") + w.ok("status")
		w.tells(out, "joined to "+server.URL, "signed in as ann with the key setup")
		files := 0
		w.must(filepath.WalkDir(w.stage, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			files++
			data, err := os.ReadFile(path)
			if strings.Contains(string(data), private) {
				t.Errorf("after login with the key of %s, %s holds the private half", how, path)
			}
			return err
		}))
		if files == 0 || strings.Contains(out, private) {
			t.Errorf("the private half is said, or nothing was searched: %d files\n%s", files, out)
		}
		w.ok("login", server.URL)
	}
}
