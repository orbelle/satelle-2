// Command satelle-site is satelle.dev's public site (SPEC 17.1, 17.4.2,
// decision 17): the landing, product and docs pages, served from its own
// standard-library listener. It is stateless: no secrets, no database, no
// sessions and no cookies. It imports only site/, web/assets/ and the
// standard library, and knows the server only as SATELLE_SITE_SERVER_URL.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/site"
)

// Version is stamped from satelle-site.version in .version; Commit is the
// Git commit the binary is built from.
var (
	Version = "dev"
	Commit  = ""
)

const usage = "usage: satelle-site serve [--addr HOST:PORT] | satelle-site version\n" +
	"configuration: " + site.ServerSetting + " (the server's origin, e.g. https://app.satelle.dev)"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr, nil); err != nil {
		fmt.Fprintln(os.Stderr, "satelle-site:", err)
		os.Exit(1)
	}
}

// run is main without the process: ready, when set, receives the listening
// address once the site accepts connections.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, ready chan<- string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "serve":
		return serve(ctx, args[1:], getenv, stderr, ready)
	case "version", "--version":
		line := "satelle-site " + Version
		if Commit != "" {
			line += " commit " + Commit
		}
		fmt.Fprintln(stdout, line)
		return nil
	}
	return errors.New(usage)
}

func serve(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer, ready chan<- string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return errors.New(usage)
	}
	h, err := site.New(site.Config{Server: getenv(site.ServerSetting), Version: Version})
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	logger := log.New(stderr, "", log.LstdFlags)
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          logger,
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	logger.Printf("satelle-site %s listening on %s", Version, ln.Addr())
	if ready != nil {
		ready <- ln.Addr().String()
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil {
		return err
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
