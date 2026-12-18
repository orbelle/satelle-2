package integration

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type newerLedger struct {
	name    string
	repo    string
	runtime string
	raw     string
}

func sqliteFactory(t *testing.T, c *cli) (string, string) {
	t.Helper()
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	c.run(repo, true, "+++\ntitle = \"Before the newer build\"\n+++\n", "story", "new", "-")
	return repo, filepath.Join(repo, ".satelle", "runtime")
}

func fileFactory(t *testing.T) (string, string) {
	t.Helper()
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q", "-b", "main")
	project := filepath.Join(repo, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), "name = \"old\"\nmode = \"observe\"\n\n[members.self]\n")
	runtime := filepath.Join(project, "runtime")
	if _, err := factory.InitOwned(runtime, "old", factory.Owner{Name: os.Getenv("USER"), OSUser: os.Getenv("USER")}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(runtime, "state.json")); err != nil {
		t.Fatalf("the file store fixture holds no state.json: %v", err)
	}
	return repo, runtime
}

func newerLedgers(t *testing.T, c *cli) []newerLedger {
	t.Helper()
	var out []newerLedger

	repo, runtime := sqliteFactory(t, c)
	tamperLedgerDB(t, runtime, func(db *sql.DB) error {
		res, err := db.Exec(`UPDATE events SET canonical = replace(canonical, '{"seq":2,', '{"seq":2,"Workflow":"delivery",') WHERE seq = 2`)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fmt.Errorf("the unknown field went into %d events", n)
		}
		_, err = db.Exec("UPDATE meta SET verified = 0")
		return err
	})
	out = append(out, newerLedger{"sqlite unknown field", repo, runtime, `json: unknown field "Workflow"`})

	repo, runtime = sqliteFactory(t, c)
	tamperLedgerDB(t, runtime, func(db *sql.DB) error {
		if _, err := db.Exec("UPDATE meta SET schema = 4"); err != nil {
			return err
		}
		_, err := db.Exec(`UPDATE head SET state = replace(state, '{"Schema":3,', '{"Schema":4,')`)
		return err
	})
	out = append(out, newerLedger{"sqlite newer schema", repo, runtime, "ledger.db: the ledger is at schema 4, newer than schema 3"})

	repo, runtime = fileFactory(t)
	path := filepath.Join(runtime, "state.json")
	b := mustRead(t, path)
	newer := strings.Replace(b, `{"Schema":3,`, `{"Schema":4,`, 1)
	if newer == b {
		t.Fatalf("the file store fixture does not start with schema 3: %.40s", b)
	}
	writeFile(t, path, newer)
	out = append(out, newerLedger{"file newer schema", repo, runtime, "state.json: the ledger is at schema 4, newer than schema 3"})
	return out
}

func runtimeFiles(t *testing.T, runtime string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(runtime, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(runtime, path)
		lines = append(lines, fmt.Sprintf("%s %x", rel, sha256.Sum256(b)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func ledgerContent(t *testing.T, runtime string) string {
	t.Helper()
	if _, err := os.Stat(filepath.Join(runtime, factory.LedgerDB)); err != nil {
		return mustRead(t, filepath.Join(runtime, "state.json"))
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(runtime, factory.LedgerDB)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var b strings.Builder
	for _, q := range []string{"SELECT seq, hash, canonical FROM events ORDER BY seq", "SELECT seq, hash, state FROM head", "SELECT hub, schema, 0 FROM meta"} {
		rows, err := db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var a, h, v any
			if err := rows.Scan(&a, &h, &v); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%v %v %s\n", a, h, v)
		}
		rows.Close()
	}
	return b.String()
}

func TestAC1AC4UpdateVersionAndHelpNeverOpenANewerLedger(t *testing.T) {
	c := newCLI(t)
	outside := testutil.TempDir(t)
	repo, runtime := fileFactory(t)
	path := filepath.Join(runtime, "state.json")
	b := mustRead(t, path)
	unknown := strings.Replace(b, `{"Schema":3,`, `{"Schema":3,"Workflow":"delivery",`, 1)
	if unknown == b {
		t.Fatalf("the file store fixture does not start with schema 3: %.40s", b)
	}
	writeFile(t, path, unknown)
	ledgers := append(newerLedgers(t, c), newerLedger{"file unknown field", repo, runtime, `json: unknown field "Workflow"`})
	for _, l := range ledgers {
		before := runtimeFiles(t, l.runtime)
		for _, args := range [][]string{{"update"}, {"version"}, {"help"}, {"help", "commands"}} {
			code, out, errOut := c.exec(l.repo, "", nil, args...)
			wantCode, wantOut, wantErr := c.exec(outside, "", nil, args...)
			if code != wantCode || out != wantOut || errOut != wantErr {
				t.Fatalf("%s: satelle %v in the factory: exit %d\n%s%s\nwant as outside any factory: exit %d\n%s%s",
					l.name, args, code, out, errOut, wantCode, wantOut, wantErr)
			}
			if strings.Contains(out+errOut, "this factory's ledger was written by a newer satelle") || strings.Contains(out+errOut, l.raw) {
				t.Fatalf("%s: satelle %v read the ledger:\n%s%s", l.name, args, out, errOut)
			}
		}
		if after := runtimeFiles(t, l.runtime); after != before {
			t.Fatalf("%s: update, version or help touched the runtime:\nbefore\n%s\nafter\n%s", l.name, before, after)
		}
	}
}

func TestAC2AC4EveryOtherCommandRefusesANewerLedgerNamingTheRepair(t *testing.T) {
	c := newCLI(t)
	story := filepath.Join(testutil.TempDir(t), "story.md")
	writeFile(t, story, "+++\ntitle = \"After the newer build\"\n+++\n")
	refusal := fmt.Sprintf("satelle: refused: this factory's ledger was written by a newer satelle than this one (%s); update it with: satelle update", builtVersion(t, c))
	commands := [][]string{
		{"status"}, {"status", "--json"}, {"tui"}, {"story", "list"}, {"story", "new", story},
		{"show", "sto_00000000"}, {"doctor"}, {"principal", "add", "ada", "--kind", "agent", "--roles", "developer"},
		{"park", "sto_00000000"}, {"serve", "--once"}, {"validate"}, {"whoami"}, {"hub", "token", "ls"},
		{"factory", "doctor"}, {"factory", "doctor", "--json"}, {"factory", "setup"},
		{"init"}, {"init", "--first-ledger"}, {"serve", "--self-test"},
	}
	for _, l := range newerLedgers(t, c) {
		git(t, l.repo, "add", ".satelle/satelle.toml")
		git(t, l.repo, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "commit", "-q", "-m", "the substrate")
		before := ledgerContent(t, l.runtime)
		for _, args := range commands {
			code, out, errOut := c.exec(l.repo, "", nil, args...)
			if code == 0 {
				t.Fatalf("%s: satelle %v exited 0 on a newer ledger:\n%s%s", l.name, args, out, errOut)
			}
			if n := strings.Count(out+errOut, refusal); n != 1 {
				t.Fatalf("%s: satelle %v printed the refusal %d times, want once:\n%s%s", l.name, args, n, out, errOut)
			}
			at, raw := strings.Index(errOut, refusal), strings.Index(errOut, l.raw)
			if raw < 0 || raw < at+len(refusal) {
				t.Fatalf("%s: satelle %v: the decoder error %q is not after the refusal line:\n%s", l.name, args, l.raw, errOut)
			}
			if strings.Contains(errOut[:at], l.raw) || strings.Contains(out, l.raw) {
				t.Fatalf("%s: satelle %v printed the decoder error before the refusal:\n%s%s", l.name, args, out, errOut)
			}
			if after := ledgerContent(t, l.runtime); after != before {
				t.Fatalf("%s: satelle %v changed the newer ledger", l.name, args)
			}
		}
	}
}

func TestAC3ALedgerThisBuildUnderstandsIsReadAndWrittenAsBefore(t *testing.T) {
	c := newCLI(t)
	repo, runtime := sqliteFactory(t, c)
	old, oldRuntime := fileFactory(t)
	story := "+++\ntitle = \"Understood\"\n+++\n"
	for _, f := range []struct{ repo, runtime string }{{repo, runtime}, {old, oldRuntime}} {
		for _, args := range [][]string{{"status", "--json"}, {"story", "list"}, {"story", "new", "-"}, {"version"}} {
			code, out, errOut := c.exec(f.repo, story, nil, args...)
			if code != 0 || strings.Contains(out+errOut, "this factory's ledger was written by a newer satelle") {
				t.Fatalf("satelle %v on a ledger this build understands: exit %d\n%s%s", args, code, out, errOut)
			}
		}
		s, err := factory.ReadSnapshot(f.runtime)
		if err != nil {
			t.Fatal(err)
		}
		titles := 0
		for _, it := range s.Items {
			if it.Fields["title"] == "Understood" {
				titles++
			}
		}
		if titles != 1 {
			t.Fatalf("%s: the story written after the change is not in the ledger once: %d", f.runtime, titles)
		}
	}
}

func builtVersion(t *testing.T, c *cli) string {
	t.Helper()
	out := c.expect(0, testutil.TempDir(t), "version")
	fields := strings.Fields(out)
	if len(fields) < 2 || fields[0] != "satelle" {
		t.Fatalf("satelle version: %q", out)
	}
	return fields[1]
}
