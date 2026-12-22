package testutil

import "os"

const (
	PublishedLine   = "2.3"
	ServerBuildStep = "RUN sh scripts/build-satelle-server.sh /satelle-server\n"
)

var toolchainVariables = []string{"PATH", "HOME", "TMPDIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME",
	"GOROOT", "GOPATH", "GOCACHE", "GOMODCACHE", "GOENV", "GOFLAGS", "GOPROXY", "GOPRIVATE", "GONOPROXY",
	"GONOSUMDB", "GOSUMDB", "GOINSECURE", "GOTOOLCHAIN", "GOWORK", "GOEXPERIMENT", "GOAMD64", "GOARM64",
	"GODEBUG", "GOTMPDIR", "GOCOVERDIR", "GOTELEMETRY", "CGO_ENABLED", "CC", "CXX",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"}

func ToolchainEnv() []string {
	var env []string
	for _, k := range toolchainVariables {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}
