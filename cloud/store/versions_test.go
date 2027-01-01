package store_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const uses = `
SELECT c.relname, format('column %s.%s %s, not null %s, %s', c.relname, a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull, coalesce(pg_get_expr(d.adbin, d.adrelid), a.attidentity::text)), false, ARRAY[]::text[]
	FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped LEFT JOIN pg_attrdef d ON d.adrelid = c.oid AND d.adnum = a.attnum
	WHERE c.relnamespace = 'cloud'::regnamespace AND c.relkind = 'r'
UNION ALL SELECT c.relname, format('%s may %s %s.%s', r, p, c.relname, a.attname), false, ARRAY[]::text[]
	FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped, unnest(ARRAY[$1::text, $2::text]) r, unnest(ARRAY['SELECT', 'INSERT', 'UPDATE']) p
	WHERE c.relnamespace = 'cloud'::regnamespace AND c.relkind = 'r' AND has_column_privilege(r, c.oid, a.attnum, p)
UNION ALL SELECT c.relname, format('%s may DELETE %s', r, c.relname), false, ARRAY[]::text[]
	FROM pg_class c, unnest(ARRAY[$1::text, $2::text]) r WHERE c.relnamespace = 'cloud'::regnamespace AND c.relkind = 'r' AND has_table_privilege(r, c.oid, 'DELETE')
UNION ALL SELECT c.relname, c.relname || '.' || a.attname, false, ARRAY[]::text[]
	FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped WHERE c.relnamespace = 'cloud'::regnamespace AND c.relkind = 'r'
UNION ALL SELECT c.relname, format('column %s.%s must be given', c.relname, a.attname), true, ARRAY[]::text[]
	FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
	WHERE c.relnamespace = 'cloud'::regnamespace AND c.relkind = 'r' AND a.attnotnull AND NOT a.atthasdef AND a.attidentity = ''
UNION ALL SELECT c.relname, format('rule of %s: %s', c.relname, pg_get_constraintdef(k.oid)), true,
	ARRAY(SELECT c.relname || '.' || attname FROM pg_attribute WHERE attrelid = c.oid AND attnum = ANY (k.conkey))
	FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid WHERE k.connamespace = 'cloud'::regnamespace
UNION ALL SELECT c.relname, format('rule of %s: %s', c.relname, pg_get_indexdef(i.indexrelid)), true, ARRAY[]::text[]
	FROM pg_index i JOIN pg_class c ON c.oid = i.indrelid WHERE c.relnamespace = 'cloud'::regnamespace AND i.indisunique AND NOT EXISTS (SELECT FROM pg_constraint WHERE conindid = i.indexrelid)
UNION ALL SELECT c.relname, format('rule of %s: %s', c.relname, pg_get_triggerdef(t.oid)), true, ARRAY[]::text[]
	FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid WHERE c.relnamespace = 'cloud'::regnamespace AND NOT t.tgisinternal`

func breaks(t *testing.T, schema store.Versions) (found []string) {
	t.Helper()
	d := cloudtest.Empty(t)
	conn := connect(t, d.Owner)
	var before, tables map[string]bool
	for i, v := range schema {
		pool, err := schema[:i+1].SetUp(t.Context(), d.Setup(cloudtest.Ann), nil, silent)
		must(t, err)
		pool.Close()
		rows, err := conn.Query(t.Context(), uses, d.ServerRole, d.HubRole)
		must(t, err)
		now, held := map[string]bool{}, map[string]bool{}
		var changed []string
		for rows.Next() {
			var table, line string
			var binds bool
			var columns []string
			must(t, rows.Scan(&table, &line, &binds, &columns))
			now[line], held[table] = true, true
			if binds && tables[table] && !before[line] && (len(columns) == 0 || slices.ContainsFunc(columns, func(c string) bool { return before[c] })) {
				changed = append(changed, "adds "+line)
			}
		}
		must(t, rows.Err())
		for line := range before {
			if !now[line] {
				changed = append(changed, "takes away "+line)
			}
		}
		lowest := 1
		if i > 0 {
			lowest = schema[i-1].Lowest
		}
		if v.Lowest < lowest || v.Lowest > max(i, 1) {
			found = append(found, fmt.Sprintf("version %d: the lowest version is %d, and it must be from %d to %d", i+1, v.Lowest, lowest, max(i, 1)))
		}
		if v.Lowest == lowest {
			for _, c := range changed {
				found = append(found, fmt.Sprintf("version %d %s, and the lowest version is still %d", i+1, c, lowest))
			}
		}
		before, tables = now, held
	}
	return found
}

func TestAC1NoVersionOfTheSchemaTakesAwayWhatTheReleaseBeforeItUses(t *testing.T) {
	t.Parallel()
	if found := breaks(t, store.Schema); len(found) != 0 {
		t.Errorf("AC1: %s", strings.Join(found, "\n"))
	}
	first := store.Schema[0]
	then := func(lowest int, tables string) store.Version {
		return store.Version{Tables: tables, Rights: first.Rights, Lowest: lowest}
	}
	fewer := then(1, "")
	fewer.Rights = slices.DeleteFunc(slices.Clone(first.Rights), func(right string) bool { return right == "factories INSERT" })
	for name, c := range map[string]struct {
		want  string
		later []store.Version
	}{
		"additive": {"", []store.Version{then(1, `CREATE TABLE cloud.keys (key text PRIMARY KEY, account bigint NOT NULL REFERENCES cloud.accounts);
			ALTER TABLE cloud.devices ADD COLUMN key text UNIQUE REFERENCES cloud.keys; ALTER TABLE cloud.accounts ADD COLUMN seen boolean NOT NULL DEFAULT false; CREATE INDEX ON cloud.events (hash)`)}},
		"a column is dropped":                  {"takes away column devices.machine", []store.Version{then(1, "ALTER TABLE cloud.devices DROP COLUMN machine")}},
		"a table is renamed":                   {"takes away column sessions.expires", []store.Version{then(1, "ALTER TABLE cloud.sessions RENAME TO seats; CREATE VIEW cloud.sessions AS SELECT hash FROM cloud.seats")}},
		"a type is changed":                    {"takes away column events.sequence", []store.Version{then(1, "ALTER TABLE cloud.events ALTER COLUMN sequence TYPE numeric")}},
		"a default is dropped":                 {"takes away column credentials.made", []store.Version{then(1, "ALTER TABLE cloud.credentials ALTER COLUMN made DROP DEFAULT")}},
		"a new column must be given":           {"adds column devices.key must be given", []store.Version{then(1, "ALTER TABLE cloud.devices ADD COLUMN key text NOT NULL")}},
		"a new rule on an old table":           {"adds rule of factories", []store.Version{then(1, "ALTER TABLE cloud.factories ADD CHECK (name <> 'x')")}},
		"a new unique index on an old table":   {"adds rule of accounts", []store.Version{then(1, "CREATE UNIQUE INDEX ON cloud.accounts (email)")}},
		"a right is taken":                     {"may INSERT factories.name", []store.Version{fewer}},
		"the release before cannot start":      {"the lowest version is 2, and it must be from 1 to 1", []store.Version{then(2, "ALTER TABLE cloud.devices DROP COLUMN machine")}},
		"the lowest version goes back":         {"the lowest version is 1, and it must be from 2 to 3", []store.Version{then(1, ""), then(2, ""), then(1, "")}},
		"taken away a release after its use":   {"", []store.Version{then(1, ""), then(2, "ALTER TABLE cloud.devices DROP COLUMN machine")}},
		"a second thing with no higher lowest": {"takes away column devices.refused", []store.Version{then(1, ""), then(2, "ALTER TABLE cloud.devices DROP COLUMN machine"), then(2, "ALTER TABLE cloud.devices DROP COLUMN refused")}},
	} {
		found := breaks(t, append(store.Versions{first}, c.later...))
		if (c.want == "") != (len(found) == 0) || !strings.Contains(strings.Join(found, "\n"), c.want) {
			t.Errorf("AC1: %s: %q", name, found)
		}
	}
}

func TestTheTablesOfTheOldStateAreGoneOnceTheServerHasSetUpTheSchema(t *testing.T) {
	t.Parallel()
	old := []string{"forms", "state_acts", "state_items", "state_lines", "state_rows", "state_sets", "state_strays", "state_troubles", "states"}
	const there = "SELECT relname::text FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind = 'r' AND relname = ANY ($1) ORDER BY 1"
	for name, filled := range map[string]bool{"a new database": false, "one that the release before has filled": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := cloudtest.Empty(t)
			conn := connect(t, d.Owner)
			if filled {
				before, err := store.Schema[:47].SetUp(t.Context(), d.Setup(cloudtest.Ann), nil, silent)
				must(t, err)
				before.Close()
				cloudtest.Exec(t, d.Owner,
					"INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('stand-in', 'sub-ann', 'ann@example.com', 'ann')",
					"INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts",
					"INSERT INTO cloud.forms (form, layout) VALUES ('f', '{}')",
					"INSERT INTO cloud.states (factory, form) SELECT id, 'f' FROM cloud.factories",
					`INSERT INTO cloud.state_items SELECT factory, form, 'sto_1', 0, true, false, '', '', '', '', false, 1, changed, changed, changed, changed, NULL,
						true, false, false, false, false, false, false, 'a', 'a', 'a', 'a', 'a', '', '', '', 'a', '{}', '{}', '{}', '{}', '{}' FROM cloud.states`,
					"INSERT INTO cloud.state_sets SELECT factory, form, 'one', '' FROM cloud.states",
					"INSERT INTO cloud.state_acts SELECT factory, form, 'act', '' FROM cloud.states",
					"INSERT INTO cloud.state_troubles SELECT factory, form, 1, NULL, '' FROM cloud.states",
					"INSERT INTO cloud.state_strays SELECT factory, form, 1, changed, '' FROM cloud.states",
					"INSERT INTO cloud.state_rows SELECT factory, form, 'active', 0, 'sto_1', '' FROM cloud.states",
					"INSERT INTO cloud.state_lines SELECT factory, form, 'act', 'sto_1', true, '' FROM cloud.states")
				cloudtest.Hold(t, d.Owner, 1, cloudtest.Ledger(1, "{}"))
				if got := column(t, conn, there, old); !slices.Equal(got, old) {
					t.Fatalf("the release before has the tables %q", got)
				}
			}
			_, err := started(t, d.Setup(cloudtest.Ann))
			must(t, err)
			if got := column(t, conn, there, old); len(got) != 0 {
				t.Errorf("the database still has the tables %q", got)
			}
			if n := count(t, conn, "SELECT count(*) FROM cloud.events"); filled && n != 1 {
				t.Errorf("the ledger of one event has %d", n)
			}
		})
	}
}

func TestAProgramThatNeedsTheOldStateRefusesToStartAndNamesTheVersionItNeeds(t *testing.T) {
	t.Parallel()
	d := cloudtest.Migrated(t)
	for version, want := range map[int]string{45: "needs a program of version 46 or later, and this program is of version 45", 46: "", 47: ""} {
		pool, err := store.Schema[:version].SetUp(t.Context(), d.Setup(cloudtest.Ann), nil, silent)
		if err == nil {
			pool.Close()
		}
		if (want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("a program of version %d starts with %v", version, err)
		}
	}
}
