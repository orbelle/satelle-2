package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const NoRoom = "no room for the database of the tests: "

var (
	logged   = regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d+ \S+ \[\d+\] (?:LOG|WARNING|ERROR|FATAL|PANIC|DETAIL):  (.*)$`)
	cutShort = regexp.MustCompile(`^could not extend file .*: wrote only \d+ of \d+ bytes`)
)

func StartWithin(ctx context.Context, kb int) (address string, end func(code int, out io.Writer), err error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	password := hex.EncodeToString(b[:])
	id, port, remove, err := publish(ctx, "satelle-test-postgres-", 5432, append([]string{"--rm", "--label", "satelle-test-postgres=1",
		"--tmpfs", dataMount(kb), "-e", "POSTGRES_PASSWORD=" + password,
		"--entrypoint", "sh", Image, "-c", tied, "sh", "postgres"}, Settings...)...)
	if err != nil {
		return "", nil, err
	}
	address = fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%d/postgres?sslmode=disable", password, port)
	if err := answers(ctx, address, id, port); err != nil {
		remove()
		return "", nil, err
	}
	return address, func(code int, out io.Writer) {
		defer remove()
		if code != 0 && outOfRoom(logOf(id)) {
			fmt.Fprintf(out, "%sits container has a limit of %d MB, and Postgres reached it\n", NoRoom, kb>>10)
		}
	}, nil
}

func logOf(container string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "logs", container).CombinedOutput()
	if err != nil {
		return ""
	}
	return string(out)
}

func outOfRoom(log string) bool {
	for _, line := range logged.FindAllStringSubmatch(log, -1) {
		said := line[1]
		if strings.Contains(said, "shared memory segment") {
			continue
		}
		if strings.HasSuffix(said, ": No space left on device") || cutShort.MatchString(said) {
			return true
		}
	}
	return false
}

func Fill(ctx context.Context, address string, ends bool) error {
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if !ends {
		_, err := conn.Exec(ctx, "CREATE UNLOGGED TABLE filled AS SELECT g, md5(g::text) FROM generate_series(1, 3000000) g")
		return err
	}
	if _, err := conn.Exec(ctx, "COPY (SELECT repeat('x', 999) FROM generate_series(1, 70000)) TO '/var/lib/postgresql/data/filled'"); err != nil {
		return err
	}
	for range 100 {
		if _, err = conn.Exec(ctx, "SELECT pg_logical_emit_message(false, 'filled', repeat('x', 1000000))"); err != nil {
			break
		}
	}
	if err == nil {
		return errors.New("Postgres did not end although its data has no room")
	}
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		again, err := pgx.Connect(ctx, address)
		if err == nil {
			again.Close(ctx)
			continue
		}
		var answer *pgconn.PgError
		if !errors.As(err, &answer) {
			return ctx.Err()
		}
	}
	return errors.New("Postgres still answers although its data has no room")
}
