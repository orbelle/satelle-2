package serverload

import (
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestAC2NeitherTestPostgresWaitsForTheDisk(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "satelle-server")
	if err := Build(t.Context(), bin, "test"); err != nil {
		t.Fatal(err)
	}
	s, err := Start(t.Context(), bin, Production)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	shared, stop, err := pgtest.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for name, url := range map[string]string{"serverload": s.PostgresURL, "pgtest": shared} {
		conn, err := pgx.Connect(t.Context(), url)
		if err != nil {
			t.Fatalf("AC2 %s: %v", name, err)
		}
		defer conn.Close(t.Context())
		for _, setting := range []string{"fsync", "synchronous_commit", "full_page_writes"} {
			var got string
			if err := conn.QueryRow(t.Context(), "SELECT current_setting($1)", setting).Scan(&got); err != nil {
				t.Fatalf("AC2 %s: %v", name, err)
			}
			if got != "off" {
				t.Errorf("AC2: the Postgres of %s runs with %s=%s, want off", name, setting, got)
			}
		}
	}
}
