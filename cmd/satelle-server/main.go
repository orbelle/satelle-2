// Command satelle-server is the satelle.dev server (SPEC 17.1, 17.3): a public
// landing page, /healthz, sign-in through the upstream OIDC provider and the
// /v1 hub of one factory. It never dispatches, runs gates or changes process.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/metrics"
)

var Version = "dev"

var Commit = ""

func versionLine(version, commit string) string {
	if commit == "" {
		return "satelle-server version " + version
	}
	return "satelle-server version " + version + " commit " + commit
}

func commit() string {
	if Commit != "" {
		return Commit
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
}

const usage = "usage: satelle-server serve [--addr HOST:PORT] (--tls-cert FILE --tls-key FILE | --behind-proxy) [--drain DURATION] [--metrics-addr HOST:PORT] | satelle-server version\n" +
	"configuration: SATELLE_SERVER_BASE_URL, SATELLE_SERVER_OIDC_ISSUER, SATELLE_SERVER_OIDC_CLIENT_ID, SATELLE_SERVER_OIDC_CLIENT_SECRET,\n" +
	"SATELLE_SERVER_OIDC_NAMESPACE, SATELLE_SERVER_OWNER_EMAIL, SATELLE_SERVER_OWNER_PRINCIPAL, SATELLE_SERVER_DATABASE_URL (the ledger, sign-ins and sessions in Postgres),\n" +
	"SATELLE_SERVER_BLOB_BUCKET (the blobs), SATELLE_SERVER_BLOB_ENDPOINT (optional: the bucket's endpoint),\n" +
	"SATELLE_SERVER_SITE_URL (optional: the public site the signed-out page links), SATELLE_SERVER_FACTORY (optional: the factory's slug in /f/<slug>),\n" +
	"SATELLE_SERVER_MCP_ORIGINS (optional: origins besides the base allowed to call /mcp), SATELLE_SERVER_LOG_LEVEL (optional: info or debug)\n" +
	"satelle-server keeps no local data: it writes only to a temporary directory, so it runs on a read-only root file system.\n" +
	"Stories are raised from the terminal (satelle story new, over /v1) or through MCP (create_story); no web page creates a story."

var retiredFlags = []string{"data", "token-files", "import-auth-files"}

func retired(args []string) error {
	for _, arg := range args {
		if arg == "--" {
			return nil
		}
		name, ok := strings.CutPrefix(arg, "-")
		if !ok {
			continue
		}
		name = strings.TrimPrefix(name, "-")
		name, _, _ = strings.Cut(name, "=")
		if slices.Contains(retiredFlags, name) {
			return fmt.Errorf("--%s is retired: satelle-server keeps no local data; its ledger, sign-ins and sessions are in SATELLE_SERVER_DATABASE_URL and its blobs in SATELLE_SERVER_BLOB_BUCKET", name)
		}
	}
	return nil
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Environ(), os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "satelle-server:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args, environ []string, getenv func(string) string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "serve":
		return serve(ctx, args[1:], environ, getenv, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, versionLine(Version, commit()))
		return nil
	}
	return errors.New(usage)
}

func serve(ctx context.Context, args, environ []string, getenv func(string) string, stderr io.Writer) error {
	if err := retired(args); err != nil {
		return err
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addr := fs.String("addr", "127.0.0.1:27652", "listen address")
	proxy := fs.Bool("behind-proxy", false, "private HTTP listener behind a TLS proxy")
	cert := fs.String("tls-cert", "", "TLS certificate")
	key := fs.String("tls-key", "", "TLS private key")
	drain := fs.Duration("drain", hub.DefaultDrain, "how long a stopping server finishes the requests in flight")
	metricsAddr := fs.String("metrics-addr", "", "private address serving /metrics (private:PORT, or a private or loopback HOST:PORT)")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *drain <= 0 {
		return errors.New(usage)
	}
	l := hub.Listen{Addr: *addr, BehindProxy: *proxy, Cert: *cert, Key: *key, Drain: *drain, ServesHealth: true}
	if err := l.Check(); err != nil {
		return err
	}
	if *metricsAddr != "" {
		if _, err := metrics.Addresses(*metricsAddr); err != nil {
			return err
		}
	}
	if err := server.RetiredSettings(environ); err != nil {
		return err
	}
	cfg := server.FromEnv(getenv)
	if err := server.Stateless(cfg); err != nil {
		return err
	}
	cfg.Version, cfg.Commit = Version, commit()
	cfg.Log = log.New(stderr, "", log.LstdFlags)
	srv, err := server.New(cfg)
	if err != nil {
		return err
	}
	defer srv.Close()
	if *metricsAddr != "" {
		stop, err := metrics.Serve(ctx, *metricsAddr, srv.Metrics.Handler(), stderr)
		if err != nil {
			return err
		}
		defer stop()
	}
	return l.Serve(ctx, srv, stderr)
}
