package pgtest

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { os.Exit(Main(m)) }

// AC5: with neither SATELLE_TEST_POSTGRES_URL nor docker, the Postgres tests
// fail with a message saying how to provide Postgres; they never skip.
func TestResolveWithoutPostgresSaysHow(t *testing.T) {
	noEnv := func(string) string { return "" }
	noDocker := func(string) (string, error) { return "", errors.New("not found") }
	_, _, err := resolve(noEnv, noDocker)
	if err == nil {
		t.Fatal("AC5: no Postgres and no docker must be an error")
	}
	for _, want := range []string{Env, "docker", Image, "README, Local checks"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("AC5: the message must name %q: %v", want, err)
		}
	}
}

// AC5: given SATELLE_TEST_POSTGRES_URL, the tests use it, and never docker.
func TestResolveUsesTheVariable(t *testing.T) {
	env := func(k string) string {
		if k == Env {
			return "postgres://u@h/db"
		}
		return ""
	}
	docker := func(string) (string, error) {
		t.Fatal("AC5: docker looked up although the variable is set")
		return "", nil
	}
	u, stop, err := resolve(env, docker)
	if err != nil || u != "postgres://u@h/db" || stop != nil {
		t.Fatalf("AC5: %q %v", u, err)
	}
}

// AC5: each test has its own schema, dropped afterwards.
func TestSchemaIsOwnAndDropped(t *testing.T) {
	var first, second string
	schemaOf := func(t *testing.T) string {
		u := Schema(t)
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		var s string
		if err := conn.QueryRow(ctx, `SELECT current_schema()`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, `CREATE TABLE probe (id int)`); err != nil {
			t.Fatal(err)
		}
		return s
	}
	t.Run("first", func(t *testing.T) { first = schemaOf(t) })
	t.Run("second", func(t *testing.T) { second = schemaOf(t) })
	if first == "" || first == second || !strings.HasPrefix(first, "t_") {
		t.Fatalf("AC5: schemas %q and %q", first, second)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.schemata WHERE schema_name IN ($1, $2)`, first, second).Scan(&n); err != nil || n != 0 {
		t.Fatalf("AC5: test schemas not dropped: %d %v", n, err)
	}
}

// AC5: a host port docker picked but another container took is retried;
// any other docker failure is not.
func TestPortCollisionIsRetried(t *testing.T) {
	for msg, want := range map[string]bool{
		": docker: Error response from daemon: ... listen tcp4 127.0.0.1:32860: bind: address already in use": true,
		": Bind for 127.0.0.1:5432 failed: port is already allocated":                                         true,
		": Unable to find image 'postgres:17-alpine' locally":                                                 false,
	} {
		if got := portCollision(msg); got != want {
			t.Errorf("AC5: portCollision(%q) = %v, want %v", msg, got, want)
		}
	}
}
