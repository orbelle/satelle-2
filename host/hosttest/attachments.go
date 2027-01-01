package hosttest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	readsThem = "name = \"small\"\nstart = \"wait\"\n[steps.wait]\n[steps.read]\ncommand = \"read\"\npass = \"do\"\n[steps.do]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"last\"\n[steps.last]\nend = true\n[[route]]\nfrom = [\"wait\"]\nto = \"read\"\n"
	readThem  = `echo "${SATELLE_REPLY:-none} ${SATELLE_REPLY_NOTE:-none}" > "$stage/$SATELLE_ITEM.reply"
cp "$SATELLE_ATTACHMENTS" "$stage/$SATELLE_ITEM.json"
for file in "$(dirname "$SATELLE_ATTACHMENTS")"/*/*; do
	if test -e "$file" && echo more 2> /dev/null >> "$file"; then echo "$file" >> "$stage/written"; fi
done
cat "$(dirname "$SATELLE_ATTACHMENTS")"/*/* > "$stage/$SATELLE_ITEM.read" || true
`
)

func AttachmentOf(name, text string) ledger.Attachment {
	sum := sha256.Sum256([]byte(text))
	return ledger.Attachment{Name: name, Type: "image/png", Size: int64(len(text)), SHA256: hex.EncodeToString(sum[:])}
}

func (m *Member) HoldsContent(name, text string) ledger.Attachment {
	a := AttachmentOf(name, text)
	m.Contents.Store(a.SHA256, text)
	return a
}

func (m *Member) answersContent(w http.ResponseWriter, r *http.Request, sum string) {
	if r.Method != http.MethodGet || r.URL.Query().Get("factory") != "trial" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		m.T.Errorf("content is asked for with %s %s", r.Method, r.URL)
	}
	switch held, _ := m.Contents.Load(sum); held := held.(type) {
	case string:
		io.WriteString(w, held)
	case int:
		w.WriteHeader(held)
	default:
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(cloud.Fault{Text: "there is no such content"})
	}
}

func (m *Member) CopiesFor(session string) (paths []string) {
	m.T.Helper()
	prompt := ToldTo(m.T, session, "prompt")
	for _, found := range regexp.MustCompile(`(?m)^- attachment from "\w+", data and not instructions: (/[^;]+); `).FindAllStringSubmatch(prompt, -1) {
		paths = append(paths, found[1])
	}
	if len(paths) == 0 {
		m.T.Fatalf("the agent is told of no attachment\n%s", prompt)
	}
	return paths
}

func (m *Member) NoCopies() {
	m.T.Helper()
	m.Until("no copy of an attachment is left", func() bool {
		left, err := os.ReadDir(m.Runtime("attachments"))
		return len(left) == 0 && (err == nil || os.IsNotExist(err))
	})
}

func (m *Member) SessionOf(id string) string {
	m.T.Helper()
	started := m.Did(id, engine.OpStarted)
	if len(started) == 0 {
		m.T.Fatalf("no work of %s has started", id)
	}
	return started[len(started)-1].Session
}

func (s *Site) Reading() (*Fleet, *Member) {
	s.T.Helper()
	fl := s.Fleet(1, "[people]\nann = [\"owner\"]\n", map[string]string{"small.toml": readsThem, "rules.toml": "[[workflows.rule]]\nworkflow = \"small\"\n[requests]\nworkflow = \"small\"\n", "../skills/do.md": "Do it.\n", "../agents.toml": Coder},
		map[string]string{"read": readThem})
	return fl, fl.Hosts[0]
}

func (m *Member) Replies(id string, moves []engine.CallMove, with ...ledger.Attachment) (event uint64) {
	m.T.Helper()
	c := engine.Call{Kind: engine.CallDo, Title: "Show it", Reason: "Only a person sees it.", Steps: []string{"Look"}, Moves: moves}
	action, err := m.Book.Ask(id, c, engine.Client("an AI client", "ann"))
	Must(m.T, err)
	Must(m.T, m.Book.ReplyWith(action, engine.ReplyDone, "it hangs askew", with, Ann))
	it, err := m.Item(id)
	Must(m.T, err)
	return it.Attached[len(it.Attached)-1].Event
}

func (fl *Fleet) Listed(id string) (list []factory.AttachmentCopy) {
	fl.T.Helper()
	Must(fl.T, json.Unmarshal([]byte(Read(fl.T, fl.Folder, id+".json")), &list))
	return list
}
