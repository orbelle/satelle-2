package hosttest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const hire = `mkdir $stage/lock || echo "$*" >> $stage/overlaps
trap 'rmdir $stage/lock' EXIT
test -n "$ONE"
echo "$*" >> $stage/calls
echo "$PWD" >> $stage/where
while [ -e $stage/holds-$1 ]; do sleep 0.1; done
if [ -e $stage/refuses-$1 ]; then cat $stage/refuses-$1; exit 1; fi
case $1 in
list)
	echo looked
	printf '{"roles":%s,"used":"3 of 20 hours","later":1,"machines":[' "$(cat $stage/roles)"
	between=
	while read -r name role why; do
		printf '%s{"name":"%s","role":"%s","replace":"%s"}' "$between" "$name" "$role" "$why"
		between=,
	done < $stage/machines
	echo ']}' ;;
start)
	new=$2-new$(grep -c '^start' $stage/calls)
	echo "$new $2" >> $stage/machines
	echo "started $new" ;;
stop)
	grep -v "^$2 " $stage/machines > $stage/left || true
	mv $stage/left $stage/machines
	echo "stopped $2" ;;
replace)
	sed "s/^$2 \\([a-z]*\\).*/$2-next \\1/" $stage/machines > $stage/left
	mv $stage/left $stage/machines
	echo "replaced $2"
	echo "$2-next" ;;
esac
`

const RoleTables = "[can_run.roles]\norchestrator = []\nbuilder = [\"small\", \"sealed\", \"asks\"]\ntester = [\"heavy\"]\n"

const OnlyFirst = "name = %q\nstart = \"first\"\n[steps.first]\n%s\npass = \"last\"\n[steps.last]\nend = true\n"

type hirings struct {
	*Fleet
	A *Member
}

func (s *Site) Hires(n int, idle, config, rules string, prime ...string) hirings {
	s.T.Helper()
	fl := s.Fleet(n, config+fmt.Sprintf("[secrets.ONE]\ncommand = \"one\"\n[secrets.TWO]\ncommand = \"two\"\n[pool]\ncommand = \"hire\"\nsecret = \"ONE\"\nidle = %q\n", idle), map[string]string{
		"small.toml":  fmt.Sprintf(OnlyFirst, "small", "command = \"hold\""),
		"heavy.toml":  fmt.Sprintf(OnlyFirst, "heavy", "command = \"hold\""),
		"sealed.toml": fmt.Sprintf(OnlyFirst, "sealed", "command = \"hold\"\nsecrets = [\"TWO\"]"),
		"asks.toml":   fmt.Sprintf(OnlyFirst, "asks", "person = \"ann\""),
		"rules.toml":  RoleTables + "[[workflows.rule]]\nworkflow = \"small\"\n" + rules,
	}, map[string]string{"hold": Hold, "one": ReadsOne, "two": "exit 1\n", "hire": hire})
	h := hirings{fl, fl.Hosts[0]}
	fl.Ready()
	if len(prime) != 0 {
		roles, err := json.Marshal(prime)
		Must(s.T, err)
		h.A.Put(map[string]string{factory.MachinesFile: Read(s.T, h.A.Root, filepath.Join(factory.Folder, factory.MachinesFile)) + fmt.Sprintf("[machines.%q]\ncan_run = %s\n", h.A.FullName(), roles)})
	}
	h.Has("roles", `{"builder":{"fewest":0,"most":2},"tester":{"fewest":0,"most":1}}`)
	h.Has("machines", "")
	return h
}

func (h hirings) Has(name, text string) {
	h.T.Helper()
	path := filepath.Join(h.Folder, name)
	Write(h.T, path+".next", text)
	Must(h.T, os.Rename(path+".next", path))
}

func (h hirings) HasNot(name string) {
	h.T.Helper()
	Must(h.T, os.Remove(filepath.Join(h.Folder, name)))
}

func (h hirings) Lines(name string) []string {
	data, _ := os.ReadFile(filepath.Join(h.Folder, name))
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}

func (h hirings) Changes() []string {
	return slices.DeleteFunc(h.Lines("calls"), func(l string) bool { return l == "list" })
}

func (h hirings) Pool(m *Member) factory.PoolStatus {
	h.T.Helper()
	now, err := m.Status(h.T.Context())
	Must(h.T, err)
	if now.Pool == nil {
		h.T.Fatal("status has no pool")
	}
	return *now.Pool
}

func (h hirings) Row(role string) share.PoolRole {
	h.T.Helper()
	rows := h.Pool(h.A).Roles
	if i := slices.IndexFunc(rows, func(r share.PoolRole) bool { return r.Role == role }); i >= 0 {
		return rows[i]
	}
	return share.PoolRole{}
}

func (h hirings) Shows(want share.PoolRole) {
	h.T.Helper()
	h.A.Until(fmt.Sprintf("status shows %+v", want), func() bool { return h.Row(want.Role) == want })
}

func (h hirings) Calls(want ...string) {
	h.T.Helper()
	h.A.Until(fmt.Sprintf("the command was asked to %q", want), func() bool { return len(h.Changes()) >= len(want) })
	if got := h.Changes(); !slices.Equal(got, want) {
		h.T.Fatalf("the command was asked to %q, and not %q", got, want)
	}
}

func (h hirings) StaysSo(want ...string) {
	h.T.Helper()
	rounds, last := 0, time.Time{}
	h.A.Until("the prime has looked again and again", func() bool {
		if at := h.Pool(h.A).At; !at.Equal(last) {
			rounds, last = rounds+1, at
		}
		return rounds > 4
	})
	h.Calls(want...)
}

func (h hirings) IdleFor(worker string, long time.Duration) {
	h.T.Helper()
	h.A.Until("the prime has looked at "+worker+" after it was idle for "+long.String(), func() bool {
		h.A.Hiring.Mu.Lock()
		since := h.A.Hiring.Idle[worker]
		h.A.Hiring.Mu.Unlock()
		return !since.IsZero() && h.Pool(h.A).At.After(since.Add(long))
	})
}

func (h hirings) Entries(operation string) (all []engine.PoolAnswer) {
	h.T.Helper()
	for _, e := range h.A.Events0() {
		if e.Operation == operation {
			var a engine.PoolAnswer
			Must(h.T, json.Unmarshal([]byte(e.Evidence), &a))
			all = append(all, a)
		}
	}
	return all
}

func (h hirings) NothingWaits() {
	h.T.Helper()
	h.Shows(share.PoolRole{Role: "builder", There: 1, Wanted: 1, Most: 2})
	h.StaysSo()
	if p := h.Pool(h.A); p.Why != "" || h.Row("builder").Waiting != 0 {
		h.T.Errorf("status shows %+v", p)
	}
}

func (h hirings) Busy(id string) {
	h.T.Helper()
	h.A.RaiseAt(id)
	h.A.Until(id+" has begun", h.A.Started(id))
}

func (h hirings) RunsRelease(number string) {
	h.A.Program.Starts("satelle " + number + " commit 0123abcd release")
}

func (h hirings) JoinedAs(machines ...string) {
	h.T.Helper()
	h.A.Until(fmt.Sprintf("the ledger has the joining of %q", machines), func() bool {
		joined := h.A.RollNow().Joined
		return len(joined) == len(machines) && !slices.ContainsFunc(slices.Collect(maps.Values(joined)), func(j engine.JoinedPool) bool { return !slices.Contains(machines, j.Machine) })
	})
}

func (h hirings) HearsAnew(machines ...string) {
	h.T.Helper()
	before := h.A.Role.Heard()
	h.A.Until(fmt.Sprintf("the prime hears %q again", machines), func() bool {
		known := h.A.Role.Known()
		return !slices.ContainsFunc(machines, func(name string) bool {
			return !slices.ContainsFunc(known, func(o cloud.Host) bool { return o.Machine == name && share.Serves(o) && o.Seen.After(before) })
		})
	})
}

func (h hirings) IsAtItsTurn(name string, called bool, due ...string) {
	h.T.Helper()
	var p factory.PoolStatus
	testutil.Until(h.T, 20*time.Millisecond, fmt.Sprintf("status says that %s is replaced and %q are still due", name, due), func() bool {
		p = h.Pool(h.A)
		var others []string
		for _, d := range p.Due {
			others = append(others, d.Machine)
		}
		return p.Replaces != nil && p.Replaces.Machine == name && p.Replaces.Called == called && slices.Equal(others, due)
	}, func() string {
		text, err := json.Marshal(p)
		Must(h.T, err)
		return fmt.Sprintf("status says of the pool %s\n%s", text, h.A.Said.String())
	})
}

func (h hirings) Limits() (found []engine.Trouble) {
	h.A.Book.View(func(_ engine.Applied, state engine.State) {
		for _, t := range state.Troubles {
			if t.Key == query.TroublePool {
				found = append(found, t)
			}
		}
	})
	return found
}
