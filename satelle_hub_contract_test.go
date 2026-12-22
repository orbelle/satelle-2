package satelle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const hubBuildStep = "RUN sh scripts/build-satelle-hub.sh /satelle-hub\n"

func TestAC3SatelleHubImageContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "satelle-hub.Dockerfile"))
	if err != nil {
		t.Fatalf("AC3: read satelle-hub.Dockerfile: %v", err)
	}
	dockerfile := string(raw)
	for _, want := range []string{
		"\nFROM scratch\n",
		"COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt\n",
		"COPY --from=build /satelle-hub /satelle-hub\n",
		"\nUSER 10001:10001\n",
		"\nEXPOSE 8080\n",
		"\nENTRYPOINT [\"/satelle-hub\", \"serve\"]\n",
		`CMD ["--behind-proxy", "--addr", "private:8080", "--metrics-addr", "private:9091"]`,
		"\nARG COMMIT=\"\"\n",
		"\nARG VERSION=\"\"\n",
		hubBuildStep,
	} {
		if !strings.Contains(dockerfile, want) {
			t.Errorf("AC3: satelle-hub.Dockerfile missing %q", want)
		}
	}
	if i := strings.LastIndex(dockerfile, "\nFROM "); i < 0 || !strings.HasPrefix(dockerfile[i:], "\nFROM scratch\n") {
		t.Error("AC3: the final stage of satelle-hub.Dockerfile must be FROM scratch")
	}
	for _, other := range []string{"satelle-server", "cmd/satelle\n", "/satelle\""} {
		if strings.Contains(dockerfile, other) {
			t.Errorf("AC3: satelle-hub.Dockerfile builds %q: each binary has its own image", other)
		}
	}
	server, err := os.ReadFile(filepath.Join(root, "satelle-server.Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(server), "/satelle-hub") || strings.Contains(string(server), "build-satelle-hub.sh") {
		t.Error("AC3: satelle-server.Dockerfile builds satelle-hub: each binary has its own image")
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "build-satelle-hub.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"version=${VERSION:-$(go run ./cmd/dist -version)}", "-X main.Version=$version -X main.Commit=$commit", "./cmd/satelle-hub"} {
		if !strings.Contains(string(script), want) {
			t.Errorf("AC3: scripts/build-satelle-hub.sh missing %q", want)
		}
	}
}
