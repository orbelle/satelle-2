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
	"syscall"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/metrics"
)

var Version = "dev"

var Commit = ""

func versionLine(version, commit string) string {
	if commit == "" {
		return "satelle-hub version " + version
	}
	return "satelle-hub version " + version + " commit " + commit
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

const usage = "usage: satelle-hub serve [--addr HOST:PORT] [--data DIR] (--tls-cert FILE --tls-key FILE | --behind-proxy) [--token-files] [--metrics-addr HOST:PORT] | satelle-hub version\n" +
	"satelle-hub serves the workers' /v1 protocol, /healthz and " + server.InfoPath + " over the volume and database satelle-server uses,\n" +
	"so a token satelle-server issued (sign-in, satelle login, device login) is accepted here.\n" +
	"configuration: the database setting satelle-server is given, in the same environment, and SATELLE_SERVER_BASE_URL (satelle-server's origin, which invitations name),\n" +
	"SATELLE_SERVER_FACTORY (optional: the factory's slug), SATELLE_SERVER_BLOB_BUCKET and SATELLE_SERVER_BLOB_ENDPOINT (optional: blobs in a bucket),\n" +
	"SATELLE_SERVER_LOG_LEVEL (optional: info or debug)"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Environ(), os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "satelle-hub:", err)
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
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addr := fs.String("addr", "127.0.0.1:27653", "listen address")
	data := fs.String("data", "/data", "hub volume")
	proxy := fs.Bool("behind-proxy", false, "private HTTP listener behind a TLS proxy")
	cert := fs.String("tls-cert", "", "TLS certificate")
	key := fs.String("tls-key", "", "TLS private key")
	tokenFiles := fs.Bool("token-files", false, "also accept the volume's hub token files (transition, break-glass)")
	metricsAddr := fs.String("metrics-addr", "", "private address serving /metrics (private:PORT, or a private or loopback HOST:PORT)")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return errors.New(usage)
	}
	l := hub.Listen{Addr: *addr, BehindProxy: *proxy, Cert: *cert, Key: *key, ServesHealth: true}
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
	cfg.Data, cfg.TokenFiles, cfg.Version, cfg.Commit = *data, *tokenFiles, Version, commit()
	cfg.Log = log.New(stderr, "", log.LstdFlags)
	srv, err := server.NewHub(cfg)
	if err != nil {
		return err
	}
	defer srv.Close()
	if *tokenFiles {
		cfg.Log.Print("token files accepted (--token-files)")
	}
	if *metricsAddr != "" {
		stop, err := metrics.Serve(ctx, *metricsAddr, srv.Metrics.Handler(), stderr)
		if err != nil {
			return err
		}
		defer stop()
	}
	return l.Serve(ctx, srv, stderr)
}
